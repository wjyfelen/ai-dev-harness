// Package spec_reachability：规范仓的「死知识」体检。
//
// 治的问题：规范写了但**没有任何入口能走到**，等于没写（rules/always-on.md §0.6）。
//
// 🔴 判据：从**入口**出发做可达性遍历。入口只有三类：① 顶层 README（README.md 英文 / README.zh-CN.md 中文，两份都算） ② rules/ ③ skills/。
// 到不了的就是死知识。**文档写在仓里不算数，能被走到才算数。**
//
// 🔴 相对路径必须按 posix 规范化解析（path.Clean）。用「剥掉开头若干 . 和 / 字符」那种字符集剥法
// 会**把 .. 也剥掉**，相对路径全解析错、报出假孤儿。
//
// 规范仓根：--repo 或 $HARNESS_HOME，默认当前目录。读的是 git ref 上的 blob
// （默认 <gitRemote>/<defaultBranch>，没配远端或取不到时退到 HEAD），不读工作区。
// git 没配 → 打印「未配置，跳过」exit 0；仓库还没有任何提交时打印「⏭ 跳过」exit 0。
// 退出码：0 无孤儿 / 1 有孤儿 / 2 = 工具自己坏了（git 读不到 ref）。
package spec_reachability

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "spec-reachability"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "规范仓「死知识」体检：从 README / rules / skills 出发走不到的 md", Status: registry.Implemented,
		Describe: map[string]any{
			"tool":    Name,
			"purpose": "规范仓的「死知识」体检：规范写了但没有任何入口（README / rules / skills）能走到 = 等于没写。",
			"usage":   "harness tool spec-reachability [--repo <dir>] [--ref <ref>] [--json]",
			"request": map[string]any{"required": []string{}, "optional": []string{
				"--repo（默认 $HARNESS_HOME 或当前目录）", "--ref（默认 <gitRemote>/<defaultBranch>，没配远端时 HEAD）", "--json"}},
			"response":              map[string]any{"fields": []string{"每份规范的可达性；无入口的列为死知识"}},
			"read_only":             true,
			"confirmation_required": false,
			"side_effects":          "无（配了 gitRemote 时会 git fetch）",
		},
		Run: run,
	})
}

var (
	entryPrefixes = []string{"skills/", "rules/"}
	mdLink        = regexp.MustCompile(`\]\(([^)]+?\.md)(?:#[^)]*)?\)`)
	httpRe        = regexp.MustCompile(`^https?:`)
)

func isEntry(f string) bool {
	if f == "README.md" || f == "README.zh-CN.md" {
		return true
	}
	for _, p := range entryPrefixes {
		if strings.HasPrefix(f, p) {
			return true
		}
	}
	return false
}

// Walk 是纯遍历：给 ref 上的 md 清单与读 blob 的函数（读不到返回 ""），返回可达集合与孤儿（按 files 顺序）。
func Walk(files []string, show func(string) string) (map[string]bool, []string) {
	exists := map[string]bool{}
	var queue []string
	for _, f := range files {
		exists[f] = true
		if isEntry(f) {
			queue = append(queue, f)
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		for _, p := range links(cur, show(cur)) {
			if exists[p] && !seen[p] {
				queue = append(queue, p)
			}
		}
	}
	return seen, orphansOf(files, seen)
}

// orphansOf 是走不到的 md（按 files 顺序）；目录自身的 README 是索引页，不算内容。
func orphansOf(files []string, seen map[string]bool) []string {
	var out []string
	for _, f := range files {
		if !seen[f] && !strings.HasSuffix(f, "/README.md") {
			out = append(out, f)
		}
	}
	return out
}

// links 解析 cur 里的相对 md 链接（跳过 http(s)），返回规范化后的仓内路径。
func links(cur, body string) []string {
	var out []string
	for _, m := range mdLink.FindAllStringSubmatch(body, -1) {
		if t := m[1]; !httpRe.MatchString(t) {
			// 🔴 只剥开头的一个 "./"，绝不能用字符集剥法（会把 .. 也吃掉）
			out = append(out, path.Clean(path.Join(path.Dir(cur), strings.TrimPrefix(t, "./"))))
		}
	}
	return out
}

// Report 是一次体检的结果。
type Report struct {
	Skipped   bool
	Ref       string
	Files     []string
	Reachable map[string]bool
	Orphans   []string
}

const gitTimeout = 15 * time.Second

// Check 对 repo 的 ref 跑一次体检。ref 为空 → <remote>/<默认分支>（取不到退 HEAD）。
func Check(ctx context.Context, c *config.Config, repo, ref string) (Report, error) {
	git := func(args ...string) (string, error) { return toolutil.Git(ctx, c, repo, gitTimeout, args...) }
	if ref == "" {
		ref = "HEAD"
		if rr := toolutil.RemoteRef(ctx, c, repo); rr != "" {
			_, _ = git("fetch", "-q", c.GitRemoteOrEmpty()) // 离线也要能跑
			if _, err := git("rev-parse", "--verify", "--quiet", rr); err == nil {
				ref = rr
			}
		}
	}
	if ref == "HEAD" {
		if _, err := git("rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
			return Report{Skipped: true, Ref: ref}, nil
		}
	}
	out, err := git("ls-tree", "-r", ref, "--name-only")
	if err != nil {
		return Report{}, fmt.Errorf("读不到 %s 的 %s（还没有提交？）", repo, ref)
	}
	var files []string
	for _, f := range strings.Split(out, "\n") {
		if strings.HasSuffix(f, ".md") {
			files = append(files, f)
		}
	}
	show := func(p string) string { s, _ := git("show", ref+":"+p); return s }
	seen, orphans := Walk(files, show)
	return Report{Ref: ref, Files: files, Reachable: seen, Orphans: orphans}, nil
}

func run(e *registry.Env) int {
	c := e.Config
	if c.Cmd("git") == "" {
		toolutil.Skip(e.Stderr, "git（HARNESS_CMD_GIT / commands.git）")
		return 0
	}
	repo, _ := filepath.Abs(toolutil.Val(e.Args, "--repo", toolutil.RepoRoot(c)))
	r, err := Check(e.Ctx, c, repo, toolutil.Val(e.Args, "--ref", ""))
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 %v\n", err)
		return 2
	}
	if r.Skipped {
		fmt.Fprintf(e.Stdout, "⏭ spec-reachability：%s 还没有任何提交，跳过（首次提交后生效）\n", repo)
		return 0
	}
	if toolutil.Has(e.Args, "--json") {
		orphans := r.Orphans
		if orphans == nil {
			orphans = []string{}
		}
		toolutil.PrintJSON(e.Stdout, struct {
			Ref       string   `json:"ref"`
			Total     int      `json:"total"`
			Reachable int      `json:"reachable"`
			Orphans   []string `json:"orphans"`
		}{r.Ref, len(r.Files), len(r.Reachable), orphans})
	} else {
		printHuman(e, r)
	}
	if len(r.Orphans) > 0 {
		return 1
	}
	return 0
}

func printHuman(e *registry.Env, r Report) {
	w := e.Stdout
	fmt.Fprintf(w, "规范仓可达性体检 @ %s\n\n", r.Ref)
	fmt.Fprintf(w, "  %d 份 md，从入口（README + rules/ + skills/）可达 %d 份\n\n", len(r.Files), len(r.Reachable))
	if len(r.Orphans) == 0 {
		fmt.Fprintln(w, "✅ 无孤儿")
		return
	}
	fmt.Fprintln(w, "🔴 没有任何入口链得到 —— 写了等于没写：")
	for _, o := range r.Orphans {
		fmt.Fprintf(w, "   %s\n", o)
	}
	fmt.Fprintln(w, "\n修法：在 README 对应索引表里补一行，或从相关规范里链过去。")
}
