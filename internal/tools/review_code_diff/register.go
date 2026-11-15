// Package review_code_diff：工具②：review 当时的版本 vs 最终版本，锚点处改没改。
//
// 只读 git，不联网。取不到版本一律 ref_unresolved，不猜。
// git 可执行文件来自 HARNESS_CMD_GIT / commands.git；没配 → 命令行入口打印「⏭ 未配置 git，跳过」exit 0；
// 作为库被调用时 Resolve() 返回 ref_unresolved 并写明原因。
// 退出码：0 正常 / 2 = 子命令不认识。
package review_code_diff

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "review-code-diff"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "review 准确率 ②：review 当时版本 vs 最终版本，锚点处改没改", Status: registry.Implemented,
		Describe: map[string]any{
			"tool": Name, "purpose": "review 当时版本与最终版本在锚点处有没有改动",
			"usage": "harness tool review-code-diff resolve --repo <p> --ts <ISO> [--sha <s>...] [--mr-sha <s>] [--branch <b>] | diff-at --repo <p> --file <rel> (--line <n>|--section <标题>) --from <sha> --to <sha>",
			"response": map[string]any{
				"resolve": "{status:ok,reviewSha,finalSha}|{status:ref_unresolved,why}",
				"diff-at": "{status:changed|unchanged|file_deleted|file_renamed|anchor_missing|ref_unresolved, hunk?, renamedTo?}",
			},
		},
		Run: run,
	})
}

// near 是行号锚点的上下窗口（±3 行）。
const near = 3

const gitTimeout = 60 * time.Second

// Result 是 resolve / diff-at 的结果（status 恒在，其余按需）。
type Result struct {
	Status    string `json:"status"`
	Why       string `json:"why,omitempty"`
	ReviewSha string `json:"reviewSha,omitempty"`
	FinalSha  string `json:"finalSha,omitempty"`
	Hunk      string `json:"hunk,omitempty"`
	RenamedTo string `json:"renamedTo,omitempty"`
}

// Tool 把 git 调用绑在一份配置上。
type Tool struct {
	Ctx context.Context
	C   *config.Config
}

// tryGit 跑 git 并 trim；失败 → ok=false。
func (t Tool) tryGit(repo string, args ...string) (string, bool) {
	out, err := toolutil.Git(t.Ctx, t.C, repo, gitTimeout, args...)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

func (t Tool) fullSha(repo, s string) string {
	out, ok := t.tryGit(repo, "rev-parse", "--verify", "--quiet", s+"^{commit}")
	if !ok {
		return ""
	}
	return out
}

// ResolveOpts 是 resolve 的输入。
type ResolveOpts struct {
	Repo, Ts, MrSha, Branch string
	Shas                    []string
}

// Resolve 取 review 当时的版本与最终版本：对话里出现过的 sha 优先，否则按时间取分支上最近一次提交。
func (t Tool) Resolve(o ResolveOpts) Result {
	if t.C.Cmd("git") == "" {
		return Result{Status: "ref_unresolved", Why: "未配置 git（HARNESS_CMD_GIT / commands.git）"}
	}
	if _, ok := t.tryGit(o.Repo, "rev-parse", "--git-dir"); !ok {
		return Result{Status: "ref_unresolved", Why: "不是 git 仓"}
	}
	branch := o.Branch
	if branch == "" {
		branch = "HEAD"
	}
	review := t.reviewSha(o, branch)
	final := ""
	if o.MrSha != "" {
		final = t.fullSha(o.Repo, o.MrSha)
	} else {
		final = t.fullSha(o.Repo, branch)
	}
	switch {
	case review == "":
		return Result{Status: "ref_unresolved", Why: "取不到 review 时版本"}
	case final == "":
		return Result{Status: "ref_unresolved", Why: "取不到最终版本"}
	}
	return Result{Status: "ok", ReviewSha: review, FinalSha: final}
}

// reviewSha：对话里出现过的 sha 优先（第一个能解析的），否则按时间取分支上最近一次提交。
func (t Tool) reviewSha(o ResolveOpts, branch string) string {
	for _, s := range o.Shas {
		if f := t.fullSha(o.Repo, s); f != "" {
			return f
		}
	}
	if o.Ts == "" {
		return ""
	}
	out, _ := t.tryGit(o.Repo, "rev-list", "-1", "--before="+o.Ts, branch)
	return out
}

var (
	headingRe = regexp.MustCompile(`^#{1,6} `)
	levelRe   = regexp.MustCompile(`^(#+) `)
	hunkRe    = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? `)
	delRe     = regexp.MustCompile(`(?m)^D\t`)
)

// SectionRange 找 md 里标题为 title 的章节，返回 1-based [起, 止)；找不到 → ok=false。
func SectionRange(text, title string) (int, int, bool) {
	ls := strings.Split(text, "\n")
	start := -1
	for i, l := range ls {
		if headingRe.MatchString(l) && strings.TrimSpace(headingRe.ReplaceAllString(l, "")) == strings.TrimSpace(title) {
			start = i
			break
		}
	}
	if start < 0 {
		return 0, 0, false
	}
	level := len(levelRe.FindStringSubmatch(ls[start])[1])
	end := len(ls)
	for i := start + 1; i < len(ls); i++ {
		if m := levelRe.FindStringSubmatch(ls[i]); m != nil && len(m[1]) <= level {
			end = i
			break
		}
	}
	return start + 1, end, true
}

// DiffOpts 是 diff-at 的输入。Line ≤ 0 视为没给行号（字符串按数字转，转不了算 0）。
type DiffOpts struct {
	Repo, File, Section, From, To string
	Line                          float64
}

// window 取锚点的行区间 [lo, hi]；锚点不存在 → ok=false。
func window(before string, o DiffOpts) (float64, float64, bool) {
	if o.Section != "" {
		s, e, ok := SectionRange(before, o.Section)
		return float64(s), float64(e - 1), ok
	}
	n := float64(len(strings.Split(before, "\n")))
	if !(o.Line >= 1 && o.Line <= n) {
		return 0, 0, false
	}
	return o.Line - near, o.Line + near, true
}

// DiffAt 判 from → to 之间，文件锚点处（行号 ±3 或整个章节）有没有改动。
func (t Tool) DiffAt(o DiffOpts) Result {
	if t.fullSha(o.Repo, o.From) == "" || t.fullSha(o.Repo, o.To) == "" {
		return Result{Status: "ref_unresolved"}
	}
	before, ok := t.tryGit(o.Repo, "show", o.From+":"+o.File)
	if !ok {
		return Result{Status: "anchor_missing"}
	}
	lo, hi, ok := window(before, o)
	if !ok {
		return Result{Status: "anchor_missing"}
	}
	ns, _ := t.tryGit(o.Repo, "diff", "--name-status", "-M", o.From, o.To, "--", o.File)
	if delRe.MatchString(ns) {
		return t.deletedOrRenamed(o)
	}
	diff, _ := t.tryGit(o.Repo, "diff", "-U0", o.From, o.To, "--", o.File)
	var hit []string
	for _, h := range parseHunks(diff) {
		if float64(h.e) >= lo && float64(h.s) <= hi {
			hit = append(hit, strings.Join(h.text, "\n"))
		}
	}
	if len(hit) == 0 {
		return Result{Status: "unchanged"}
	}
	// 只返回前 1500 字的 hunk 节省输出体积
	return Result{Status: "changed", Hunk: toolutil.Clip(strings.Join(hit, "\n"), 1500)}
}

func (t Tool) deletedOrRenamed(o DiffOpts) Result {
	all, _ := t.tryGit(o.Repo, "diff", "--name-status", "-M", o.From, o.To)
	for _, l := range strings.Split(all, "\n") {
		parts := strings.Split(l, "\t")
		if strings.HasPrefix(l, "R") && len(parts) > 2 && parts[1] == o.File {
			return Result{Status: "file_renamed", RenamedTo: parts[2]}
		}
	}
	return Result{Status: "file_deleted"}
}

type hunk struct {
	s, e int
	text []string
}

func parseHunks(diff string) []*hunk {
	var hunks []*hunk
	var cur *hunk
	for _, l := range strings.Split(diff, "\n") {
		if m := hunkRe.FindStringSubmatch(l); m != nil {
			s, _ := strconv.Atoi(m[1])
			c := 1
			if m[2] != "" {
				c, _ = strconv.Atoi(m[2])
			}
			cur = &hunk{s: s, e: s + max(c, 1) - 1, text: []string{l}}
			hunks = append(hunks, cur)
			continue
		}
		if cur != nil && (strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-")) &&
			!strings.HasPrefix(l, "+++ ") && !strings.HasPrefix(l, "--- ") {
			cur.text = append(cur.text, l)
		}
	}
	return hunks
}

// ParseLine 是行号转换：非有限数 / 转不了 → 0（= 没给行号）。
func ParseLine(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

func run(e *registry.Env) int {
	if e.Config.Cmd("git") == "" {
		toolutil.Skip(e.Stderr, "git（HARNESS_CMD_GIT / commands.git）")
		return 0
	}
	t := Tool{Ctx: e.Ctx, C: e.Config}
	a := e.Args
	arg := func(k string) string { return toolutil.Val(a, k, "") }
	var r Result
	switch {
	case len(a) > 0 && a[0] == "resolve":
		r = t.Resolve(ResolveOpts{Repo: arg("--repo"), Ts: arg("--ts"), Shas: toolutil.All(a, "--sha"), MrSha: arg("--mr-sha"), Branch: arg("--branch")})
	case len(a) > 0 && a[0] == "diff-at":
		r = t.DiffAt(DiffOpts{Repo: arg("--repo"), File: arg("--file"), Line: ParseLine(arg("--line")), Section: arg("--section"), From: arg("--from"), To: arg("--to")})
	default:
		r = Result{Status: "error", Why: "子命令只有 resolve / diff-at"}
	}
	fmt.Fprintln(e.Stdout, string(toolutil.Marshal(r, 0)))
	if r.Status == "error" {
		return 2
	}
	return 0
}
