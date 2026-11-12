// Package switch_default_guard 是 go-style §3「🔴 switch 必须显式写 default」的机械门
// （go/ast 提取在本包 checker.go）。
//
// 事件：PreToolUse:Bash，在 `git commit` 时判定。
//
// 判据（只管增量，不碰存量）：
//
//	范围 = 当前分支相对 merge-base(HEAD, <remote> 默认分支) 的改动 `.go`（工作区口径，含未暂存）。
//	一个 switch 算「本次碰过」，当且仅当：① 它的结构行（switch 头到左花括号、任一 case/default 子句头到冒号）
//	有新增/改动行；或 ② 本次在它的范围内删掉了一行 `default:`。
//	碰过的 switch：没有 default → 拦；default 既无语句也无注释 → 拦。
//
// 🔴 只认结构行：只改了某个 case 里的一行业务语句，不逼你给几百行的存量 switch 补 default。
// 🔴 用 merge-base 而不是 HEAD：本规则的修复永远可满足；正在收尾 merge（存在 MERGE_HEAD）时整体放行。
//
// 不查的：vendor/、`_test.go`、带 `Code generated ... DO NOT EDIT.` 头的生成文件。
// fail-open：不是 git 仓、没配 git、没有改动的 .go、任何异常。
// 逃生门：命令里带 `SKIP_SWITCH_DEFAULT_GUARD=1` 放行。
//
// 检查器在进程内跑，不需要 commands.go 与状态目录。
package switch_default_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/commitgate"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "switch-default-guard"

const ruleRef = "`docs/code/go-style.md` §3「🔴 switch 必须显式写 `default`」"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var skipRe = regexp.MustCompile(`SKIP_SWITCH_DEFAULT_GUARD=1`)

// IsCommit 判命令里有没有 `git commit`（`commit-tree` 之类不算）。
func IsCommit(cmd string) bool { return commitgate.IsCommit(cmd) }

func gitOK(ctx context.Context, c *config.Config, repo string, args ...string) string {
	return commitgate.GitOK(ctx, c, repo, args...)
}

// resolveBase：合并收尾中 → ""（放行）；否则 merge-base(HEAD, 远端默认分支)，取不到就退回 HEAD。
func resolveBase(ctx context.Context, c *config.Config, repo string) string {
	if gitOK(ctx, c, repo, "rev-parse", "-q", "--verify", "MERGE_HEAD") != "" {
		return ""
	}
	r := c.GitRemote()
	seen := map[string]bool{}
	for _, b := range append(c.DefaultBranches(ctx, repo), "main", "master") {
		if seen[b] {
			continue
		}
		seen[b] = true
		if mb := gitOK(ctx, c, repo, "merge-base", "HEAD", "refs/remotes/"+r+"/"+b); mb != "" {
			return mb
		}
	}
	if gitOK(ctx, c, repo, "rev-parse", "-q", "--verify", "HEAD") != "" {
		return "HEAD"
	}
	return ""
}

func readHead(path string, n int) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	r := []rune(string(b))
	if len(r) > n {
		r = r[:n]
	}
	return string(r), true
}

// Evaluate 判一个仓：返回违规；不该判（合并中 / 无 Go 改动 / git 出错）返回 nil。
func Evaluate(ctx context.Context, c *config.Config, repo string) []Violation {
	base := resolveBase(ctx, c, repo)
	if base == "" {
		return nil
	}
	diff, err := gitx.Run(ctx, c, repo, "diff", "-U0", "--no-color", "--no-ext-diff", base, "--", "*.go")
	if err != nil {
		return nil
	}
	diffs := ParseDiff(diff)
	var switches []SwitchInfo
	for rel := range diffs {
		full := filepath.Join(repo, rel)
		head, ok := readHead(full, 2048)
		if !ok || SkipFile(rel, head) {
			continue
		}
		src, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if infos, err := InspectSource(rel, src); err == nil {
			switches = append(switches, infos...)
		}
	}
	vs := Violations(switches, diffs)
	sortViolations(vs)
	return vs
}

// sortViolations 按 文件、行 排序（map 遍历无序，输出要稳定）。
func sortViolations(vs []Violation) {
	sort.SliceStable(vs, func(i, j int) bool {
		if vs[i].File != vs[j].File {
			return vs[i].File < vs[j].File
		}
		return vs[i].Line < vs[j].Line
	})
}

// DenyReason 是 deny 文案。
func DenyReason(vs []Violation) string {
	lines := make([]string, 0, len(vs))
	for _, v := range vs {
		lines = append(lines, "      "+v.File+":"+strconv.Itoa(v.Line)+"  "+v.Kind+"  "+v.Why)
	}
	return "🔴 本次改动碰到的 switch 没有显式写 `default`：\n\n" + strings.Join(lines, "\n") + "\n\n" +
		"规则：" + ruleRef + "。default 里只能是下面两种之一：\n" +
		"  · 报错 / 按失败处理：打 Error 日志、返回错误，或按「不通过」处理（fail-closed）\n" +
		"    —— 走到这里说明数据异常，或放过去可能出错 / 造成资损\n" +
		"  · 显式跳过：写一行注释说明为什么可以跳过（如「上游已过滤，这里不会出现」），再 return / continue\n" +
		"**不要写一个空的 `default:`**——那和不写一样，读代码的人分不清是有意放过还是漏想了。\n\n" +
		"改完原样重跑本命令。只判本分支相对 origin 默认分支 merge-base 的改动，存量 switch 只有在你\n" +
		"改了它的 switch 头 / case 头、或删了它的 default 时才算进来。\n\n" +
		"确有理由跳过（如这是生成代码却没带 DO NOT EDIT 头）→ 命令前加 `SKIP_SWITCH_DEFAULT_GUARD=1`，\n" +
		"并在回复里跟用户说明为什么跳。"
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.ToolName != "Bash" || p.HookEventName != "PreToolUse" {
		return hookio.Pass()
	}
	cmd := p.Command()
	if !IsCommit(cmd) || skipRe.MatchString(cmd) {
		return hookio.Pass()
	}
	repo := commitgate.RepoOfTilde(ctx, c, p.Cwd, cmd)
	if repo == "" {
		return hookio.Pass()
	}
	vs := Evaluate(ctx, c, repo)
	if len(vs) == 0 {
		return hookio.Pass()
	}
	return hookio.Deny(DenyReason(vs))
}
