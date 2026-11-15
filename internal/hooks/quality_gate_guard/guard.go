// Package quality_gate_guard 是 go-style §0 三项质量门槛的机械门（圈复杂度 + 重复率两个口径）。
//
// 事件：PreToolUse:Bash，在 `git commit` 时判定。
//
//	圈复杂度  绝对门槛：本次**新增**的函数 ≤10；棘轮：本次**改过**的既有函数，改完不许比改之前更复杂
//	重复率    绝对门槛：改动行落在重复块内的占比 <3%；棘轮：改动文件的整体重复率不得高于改动前
//
// 🔴 commit 这一刻的基准是 HEAD（「这个 commit 有没有把某个函数改得更糟」），分支累计口径归 MR/CI。
// 工具来自配置（commands.gocyclo / dupl / git）：没配 → 静默放行；配了但不可执行 → stderr 提示「本次不判定」，不 deny。
// 逃生门：命令里带 `SKIP_QUALITY_GATE=1` 放行。fail-open：任何异常、不是 git 仓、没有 Go 改动都直接放行。
package quality_gate_guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/commitgate"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// Name 是钩子名。
const Name = "quality-gate-guard"

const (
	// CxLimit 是 go-style §0：单函数圈复杂度 ≤10。
	CxLimit = 10
	// DupThreshold 是 go-style §0.3：统一用 48（默认 15 会把签名行当重复）。
	DupThreshold = "48"
	// DupRatioLimit 是 go-style §0：重复率 <3%。
	DupRatioLimit = 0.03
	// DupMinLines 是小 diff 保护：整段落在克隆里的 5 行 diff 不该被算成 100%。
	DupMinLines = 12
	// RatchetEps 是浮点毛刺容差。
	RatchetEps = 0.0005
	base       = "HEAD"
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var (
	skipRe     = regexp.MustCompile(`SKIP_QUALITY_GATE=1`)
	diffFuncRe = regexp.MustCompile(`^[ +-]\s*func\s`)
)

// env 是一次判定的上下文。
type env struct {
	ctx            context.Context
	c              *config.Config
	repo           string
	git            string
	gocyclo, dupl  string
	files          []string
	untracked      map[string]bool
	touched        map[string]bool
	cxNow          map[string]int
	cxMeta         map[string]*CycloRow
	dupNow         map[string]LineSet
	changed        map[string]LineSet
	cxBase         map[string]int
	cxBaseMeasured bool
	baseRatio      float64
	nowRatio       float64
	hasRatchet     bool
}

// rawGit 跑 git 并原样返回 stdout（不 trim：棘轮要按行数算，trim 会改掉行数）。
func (e *env) rawGit(args ...string) (string, error) {
	res, err := e.c.Runner().Run(e.ctx, sysexec.Cmd{Path: e.git, Args: append([]string{"-C", e.repo}, args...), Timeout: 30 * time.Second})
	return string(res.Stdout), err
}

// tool 跑度量工具；有命中时 gocyclo -over 退出码非 0，输出仍然有效。
func (e *env) tool(bin, dir string, args ...string) string {
	res, _ := e.c.Runner().Run(e.ctx, sysexec.Cmd{Path: bin, Args: args, Dir: dir, Timeout: 60 * time.Second})
	return string(res.Stdout)
}

// toolPath：” = 没配（能力关闭）；ok=false = 配了但不可执行（非 0 退出码打印用法不算不可用）。
func toolPath(ctx context.Context, c *config.Config, name string) (string, bool) {
	bin := c.Cmd(name)
	if bin == "" {
		return "", true
	}
	_, err := c.Runner().Run(ctx, sysexec.Cmd{Path: bin, Args: []string{"-h"}, Timeout: 10 * time.Second})
	var ee *sysexec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return bin, false
	}
	return bin, true
}

func splitNonEmpty(s string) []string {
	var out []string
	for _, x := range strings.Split(s, "\n") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// collectFiles：改动的非测试 .go（已跟踪对 HEAD 的 diff + 未跟踪），只留仍是普通文件的。
func (e *env) collectFiles() bool {
	names, err := e.rawGit("diff", "--name-only", base, "--", "*.go")
	if err != nil {
		return false
	}
	ut, _ := e.rawGit("ls-files", "--others", "--exclude-standard", "--", "*.go")
	e.untracked = map[string]bool{}
	for _, f := range splitNonEmpty(ut) {
		e.untracked[f] = true
	}
	seen := map[string]bool{}
	for _, f := range append(splitNonEmpty(names), splitNonEmpty(ut)...) {
		if seen[f] || !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		seen[f] = true
		if fi, err := os.Stat(filepath.Join(e.repo, f)); err == nil && fi.Mode().IsRegular() {
			e.files = append(e.files, f)
		}
	}
	return len(e.files) > 0
}

func (e *env) readUntracked(f string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(e.repo, f))
	return string(b), err == nil
}

// collectTouched：git diff -W 展开到整个函数（超集，安全方向）+ 未跟踪文件的全部函数。
func (e *env) collectTouched() {
	e.touched = map[string]bool{}
	if wide, err := e.rawGit("diff", "-W", base, "--", "*.go"); err == nil {
		for _, line := range strings.Split(wide, "\n") {
			if diffFuncRe.MatchString(line) {
				if n := FuncNameOfSource(line[1:]); n != "" {
					e.touched[n] = true
				}
			}
		}
	}
	for f := range e.untracked {
		if src, ok := e.readUntracked(f); ok {
			for n := range FuncNamesOfSource(src) {
				e.touched[n] = true
			}
		}
	}
}

// measureNow：当前圈复杂度（-over 0 收全，棘轮命中的低复杂度函数也报得出 file:line）、重复块、改动行。
func (e *env) measureNow() {
	rows := ParseGocyclo(e.tool(e.gocyclo, e.repo, append([]string{"-over", "0"}, e.files...)...))
	e.cxNow = MaxByName(rows)
	e.cxMeta = map[string]*CycloRow{}
	for _, r := range rows {
		if e.cxMeta[r.Name] == nil {
			e.cxMeta[r.Name] = r
		}
	}
	e.dupNow = DupLinesOfOutput(e.tool(e.dupl, e.repo, append([]string{"-threshold", DupThreshold, "-plumbing"}, e.files...)...))
	e.changed = map[string]LineSet{}
	if d, err := e.rawGit("diff", "-U0", base, "--", "*.go"); err == nil {
		e.changed = ChangedLinesOfDiff(d)
	}
	for f := range e.untracked {
		if src, ok := e.readUntracked(f); ok {
			e.changed[f] = AllLinesOfSource(src)
		}
	}
}

// writeBaseFiles 把这些文件在 base 上的版本落到 tmp；返回落成的文件与「base 上本该存在」的数量。
func (e *env) writeBaseFiles(tmp string) (baseFiles []string, expected int) {
	for _, f := range e.files {
		if _, err := e.rawGit("cat-file", "-e", base+":"+f); err != nil {
			continue // base 上是新文件，跳过是正常的
		}
		expected++
		content, err := e.rawGit("show", base+":"+f)
		if err != nil {
			continue // 该在却读不到
		}
		dst := filepath.Join(tmp, f)
		if os.MkdirAll(filepath.Dir(dst), 0o700) != nil || os.WriteFile(dst, []byte(content), 0o600) != nil {
			continue
		}
		baseFiles = append(baseFiles, f)
	}
	return baseFiles, expected
}

func lineCount(dir string, files []string) int {
	n := 0
	for _, f := range files {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			n += len(strings.Split(string(b), "\n"))
		}
	}
	return n
}

// measureBase：棘轮——把 base 版本落到临时目录同法量一次。基线为空（全是新建文件）是合法结果，
// 绝对门槛照样判；真正量不出基线的只有「base 上该有的文件读不到」，那时圈复杂度不判。
func (e *env) measureBase() {
	e.cxBase = map[string]int{}
	tmp, err := os.MkdirTemp("", "qgate-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	baseFiles, expected := e.writeBaseFiles(tmp)
	e.cxBaseMeasured = len(baseFiles) == expected
	if len(baseFiles) == 0 {
		return
	}
	e.cxBase = MaxByName(ParseGocyclo(e.tool(e.gocyclo, tmp, append([]string{"-over", "0"}, baseFiles...)...)))
	dupBase := DupLinesOfOutput(e.tool(e.dupl, tmp, append([]string{"-threshold", DupThreshold, "-plumbing"}, baseFiles...)...))
	baseTotal, nowTotal := lineCount(tmp, baseFiles), lineCount(e.repo, baseFiles)
	dupBaseLines, dupNowLines := 0, 0
	for _, f := range baseFiles { // 只比两边都存在的文件，新增文件不参与
		dupBaseLines += len(dupBase[f])
		dupNowLines += len(e.dupNow[f])
	}
	if baseTotal > 0 && nowTotal > 0 {
		e.baseRatio = float64(dupBaseLines) / float64(baseTotal)
		e.nowRatio = float64(dupNowLines) / float64(nowTotal)
		e.hasRatchet = true
	}
}

func (e *env) problems() []string {
	var out []string
	if e.cxBaseMeasured {
		if v := CxViolations(e.touched, e.cxBase, e.cxNow); len(v) > 0 {
			out = append(out, cxProblem(v, e.cxMeta))
		}
	}
	changedTotal, dupInChanged := 0, 0
	for _, f := range e.files {
		changedTotal += len(e.changed[f])
		dupInChanged += IntersectSize(e.changed[f], e.dupNow[f])
	}
	inc := 0.0
	if changedTotal > 0 {
		inc = float64(dupInChanged) / float64(changedTotal)
	}
	if inc >= DupRatioLimit && dupInChanged >= DupMinLines {
		out = append(out, incProblem(inc, changedTotal, dupInChanged, e.repo, e.c))
	}
	if e.hasRatchet && e.nowRatio > e.baseRatio+RatchetEps {
		out = append(out, ratchetProblem(e.baseRatio, e.nowRatio))
	}
	return out
}

// resolveTools 取 gocyclo / dupl：没配 → 放行（能力关闭）；配了不可执行 → stderr 提示「本次不判定」。
func (e *env) resolveTools() (hookio.Result, bool) {
	var okCy, okDu bool
	e.gocyclo, okCy = toolPath(e.ctx, e.c, "gocyclo")
	e.dupl, okDu = toolPath(e.ctx, e.c, "dupl")
	if (okCy && e.gocyclo == "") || (okDu && e.dupl == "") {
		return hookio.Pass(), false
	}
	if !okCy || !okDu {
		return hookio.Note(unusableNote(okCy, okDu)), false
	}
	return hookio.Result{}, true
}

func judge(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	git, ok := c.Need("git")
	repo := commitgate.GitOK(ctx, c, orDot(p.Cwd), "rev-parse", "--show-toplevel")
	if !ok || repo == "" {
		return hookio.Pass()
	}
	e := &env{ctx: ctx, c: c, repo: repo, git: git}
	if !e.collectFiles() {
		return hookio.Pass()
	}
	if r, ok := e.resolveTools(); !ok {
		return r
	}
	e.collectTouched()
	e.measureNow()
	e.measureBase()
	if ps := e.problems(); len(ps) > 0 {
		return hookio.Deny(Reason(ps))
	}
	return hookio.Pass()
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.ToolName != "Bash" || p.HookEventName != "PreToolUse" {
		return hookio.Pass()
	}
	cmd := p.Command()
	if !commitgate.IsCommit(cmd) || skipRe.MatchString(cmd) {
		return hookio.Pass()
	}
	return judge(ctx, p, c)
}
