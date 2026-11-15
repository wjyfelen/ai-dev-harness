// Package agent_review_check 是「起一个 agent 干活，必须配一个 review agent」的门
// （同时扫脚本与 Go 源码，Go 源码判据见 gosrc.go）。
//
// 🔴 规则：凡是起 agent 执行一件事，必须同时有一个 review agent 复核。
// 无人值守的起草腿最需要复核：没人看着、直接改正式区、写完就提 MR。
//
// 判据（逐调用点，不是逐文件）：
//
//	调用点（.go，见 gosrc.go）：经 sysexec 注入点 `Run(ctx, sysexec.Cmd{…})` 或 `exec.Command*` 起的进程，
//	且调用本身或所在函数里出现 agent 标识（内置 `claude`、`AgentCLI(`，HARNESS_AGENT_CALL_PATTERN 追加）；
//	所在函数没标注时沿包装函数追到它的调用处。
//	调用点（.js / .mjs / .cjs / .sh，给仍有脚本的使用方仓用）：exec/spawn 家族的调用，且本行或下方两行里
//	出现 agent 标识（`agentCli(` 另认上方两行）：内置认 `claude` 与 `agentCli(`。
//	① 每个调用点**上方 5 行内**必须有一条 `@agent-role:` 标注（位置绑定，不是全文计数）
//	② 同一文件里出现 draft → 必须也出现 review
//	③ `@agent-role: solo` 必须在同一行写理由
//
// 扫描对象：.go（不含 _test.go、vendor/、testdata/）与 .js / .mjs / .cjs / .sh；跳过 .git、node_modules。
//
// 退出码：0 干净 / 1 命中 / 2 工具自己坏了（目录走不下去、Go 源码解析失败、HARNESS_AGENT_CALL_PATTERN 不是合法正则）
// 用法：harness check agent-review-check [仓根，默认 .]
package agent_review_check

import (
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/textscan"
)

// Name 是门名。
const Name = "agent-review-check"

// Window 是标注必须落在调用点上方几行内。
const Window = 5

// EnvAgentPattern 是追加 agent CLI 名的环境变量。
const EnvAgentPattern = "HARNESS_AGENT_CALL_PATTERN"

const builtinAgent = `claude|agentCli[ ]*[(]|AgentCLI[ ]*[(]`

var (
	callRe     = regexp.MustCompile(`(spawnSync|spawn|execFileSync|execFile|execSync|exec)[ \t]*\(`)
	agentCliRe = regexp.MustCompile(`agentCli[ ]*[(]`)
	roleRe     = regexp.MustCompile(`@agent-role:`)
	draftRe    = regexp.MustCompile(`@agent-role:[ \t]*draft`)
	reviewRe   = regexp.MustCompile(`@agent-role:[ \t]*review`)
	soloBareRe = regexp.MustCompile(`@agent-role:[ \t]*solo[ \t]*$`)
	scanExts   = []string{".js", ".mjs", ".cjs", ".sh"}
)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "起 agent 的调用点必须标 @agent-role，起草腿必须配复核腿", Status: registry.Implemented, Run: run,
	})
}

// AgentRe 是 agent 标识正则：内置 + HARNESS_AGENT_CALL_PATTERN（非空时追加）。
func AgentRe(extra string) (*regexp.Regexp, error) {
	src := builtinAgent
	if extra != "" {
		src += "|" + extra
	}
	return regexp.Compile(src)
}

// at 是 awk 的 L[i]：越界取空串（行号 1 起）。
func at(lines []string, i int) string {
	if i < 1 || i > len(lines) {
		return ""
	}
	return lines[i-1]
}

// fileState 是单个文件的扫描累加器（局部，不与调用方共享——全局累加器会在文件之间被误清零）。
type fileState struct {
	bad, hasDraft, hasReview bool
}

// ScanFile 扫一个脚本文件（.js/.sh 家族）的行，命中写到 w（f 是显示路径），返回是否有问题。
func ScanFile(f string, lines []string, agent *regexp.Regexp, w io.Writer) bool {
	st := &fileState{}
	for i := 1; i <= len(lines); i++ {
		if isCallSite(lines, i, agent) && !annotated(f, lines, i, 1, st, w) {
			fmt.Fprintf(w, "🔴 %s:%d 起 agent，但上方 %d 行内没有 @agent-role 标注 —— 没人知道谁复核它\n", f, i, Window)
			st.bad = true
		}
	}
	return finishFile(f, st, w)
}

// finishFile 判 ②（draft 必配 review），返回该文件是否有问题。
func finishFile(f string, st *fileState, w io.Writer) bool {
	if st.hasDraft && !st.hasReview {
		fmt.Fprintf(w, "🔴 %s 有 @agent-role: draft（产出交付物的腿）却没有 @agent-role: review —— 单 agent 自写自查\n", f)
		st.bad = true
	}
	return st.bad
}

// isCallSite：exec/spawn 家族调用，且往下两行认全部标识、往上两行只认 agentCli( 入口
// （`const a = H.agentCli()` 常写在调用的上一行）。
func isCallSite(lines []string, i int, agent *regexp.Regexp) bool {
	if !callRe.MatchString(at(lines, i)) {
		return false
	}
	ctx := at(lines, i) + " " + at(lines, i+1) + " " + at(lines, i+2)
	up := at(lines, i-2) + " " + at(lines, i-1) + " " + at(lines, i)
	return agent.MatchString(ctx) || agentCliRe.MatchString(up)
}

// annotated 往上找最近一条 @agent-role:（含本行，最多 Window 行，不越过 floor 行）；
// 找到返回 true 并记 draft/review、查 solo 理由。
func annotated(f string, lines []string, i, floor int, st *fileState, w io.Writer) bool {
	for j := i; j >= i-Window && j >= floor; j-- {
		l := at(lines, j)
		if !roleRe.MatchString(l) {
			continue
		}
		st.hasDraft = st.hasDraft || draftRe.MatchString(l)
		st.hasReview = st.hasReview || reviewRe.MatchString(l)
		if soloBareRe.MatchString(l) {
			fmt.Fprintf(w, "🔴 %s:%d @agent-role: solo 没写理由 —— 豁免必须说明为什么这条腿不产出交付物\n", f, j)
			st.bad = true
		}
		return true
	}
	return false
}

func scannable(base string) bool {
	for _, e := range scanExts {
		if strings.HasSuffix(base, e) {
			return true
		}
	}
	return false
}

func wanted(base string) bool { return scannable(base) || strings.HasSuffix(base, ".go") }

// Scan 扫仓根 root，输出写到 w，返回退出码。
func Scan(root string, agent *regexp.Regexp, w io.Writer) int {
	files, err := textscan.Load(root, textscan.Options{ExcludeDirs: []string{".git", "node_modules"}, Match: wanted})
	if err != nil {
		fmt.Fprintf(w, "🔴 agent-review-check：遍历失败 —— 门自己坏了（%v）\n", err)
		return 2
	}
	var goFiles []textscan.File
	found, bad := 0, 0
	for _, f := range files {
		switch {
		case strings.HasSuffix(f.Rel, ".go"):
			if isGoSource(f.Rel) {
				goFiles = append(goFiles, f)
			}
		case scannable(path.Base(f.Rel)):
			found++
			if ScanFile(f.Path, f.Lines, agent, w) {
				bad++
			}
		}
	}
	goBad, direct, err := ScanGo(goFiles, agent, w)
	if err != nil {
		fmt.Fprintf(w, "🔴 agent-review-check：%v —— 门自己坏了\n", err)
		return 2
	}
	return verdict(w, found+len(goFiles), direct, bad+goBad)
}

func verdict(w io.Writer, found, direct, bad int) int {
	switch {
	case found == 0:
		fmt.Fprintln(w, "✅ agent-review-check：本仓没有 .go / .js / .sh 可扫，不适用，跳过")
		return 0
	case bad == 0:
		fmt.Fprintf(w, "✅ agent-review-check：扫了 %d 个文件（Go 源码里直接起 agent 的调用点 %d 个），起 agent 的调用点都配了复核腿或写明了豁免理由\n", found, direct)
		return 0
	}
	fmt.Fprintf(w, "—— %d 个文件命中。改法：起草腿在起 agent 的调用**上方 %d 行内**标 `// @agent-role: draft`，\n", bad, Window)
	fmt.Fprintln(w, "   复核腿标 `// @agent-role: review`；只读/查询、不产出交付物的标 `// @agent-role: solo <一句理由>`。")
	fmt.Fprintln(w, "   Go 里经包装函数（如 runAgent）起 agent 的，标在包装函数的每个调用处即可。")
	return 1
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 && e.Args[0] != "" {
		root = e.Args[0]
	}
	agent, err := AgentRe(e.Config.Env(EnvAgentPattern))
	if err != nil {
		fmt.Fprintf(e.Stdout, "🔴 agent-review-check：HARNESS_AGENT_CALL_PATTERN 不是合法正则 —— 门自己坏了（%v）\n", err)
		return 2
	}
	return Scan(root, agent, e.Stdout)
}
