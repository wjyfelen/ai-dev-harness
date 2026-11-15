// Package go_lint_guard 是「改完 Go 代码就跑一遍 golangci-lint」的机械门。
//
// 事件：PostToolUse:Bash 记录跑过哪些目录的 lint；PreToolUse:Bash 在 `git commit` 时判定。
//
// 判据（三个条件缺一不可，同 pkg-test-coverage-guard 的形状）：
//   - 真的执行过 golangci-lint（不是命令里提到这几个字；形态来自配置 lintCommandPattern，没配 = 本钩子关闭）
//   - 覆盖到改动文件所在目录
//   - 晚于该目录最后一次 .go 修改（跑完又接着改，等于没跑）
//
// 为什么拦在 commit：「改完就跑」不是可观测事件；`git commit` 是唯一必然触发的边界。
// 为什么不在钩子里直接跑：大仓一次 lint 要几分钟，钩子有超时；且「跑失败」与「没跑起来」长得一样。
//
// fail-open：没配 golangci-lint（静默）/ 配了不可执行（stderr 提示一行）、仓里没有 .golangci.yml、任何异常。
// 逃生门：命令里带 `SKIP_GO_LINT_GUARD=1` 放行。
package go_lint_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/commitgate"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// Name 是钩子名。
const Name = "go-lint-guard"

const (
	stateName = "go-lint"
	maxRuns   = 400
	runTTL    = 24 * time.Hour
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var skipRe = regexp.MustCompile(`SKIP_GO_LINT_GUARD=1`)

// Spec 是「跑过 golangci-lint」的覆盖口径：不给包参数默认 `./...`；根目录做 realpath。
func Spec(lintRe *regexp.Regexp) commitgate.CoverageSpec {
	return commitgate.CoverageSpec{Re: lintRe, Verb: "run", Default: "./...", Norm: true}
}

func record(p *hookio.Payload, c *config.Config, lintRe *regexp.Regexp, sf string) hookio.Result {
	cov := commitgate.CoverageOf(Spec(lintRe), p.Command(), p.Cwd)
	if len(cov) == 0 {
		return hookio.Pass()
	}
	runs := loadRuns(c, sf)
	ts := c.Now().UnixMilli()
	for _, cv := range cov {
		cv.TS = ts
		runs = append(runs, cv)
	}
	_ = commitgate.SaveRuns(sf, runs, maxRuns)
	return hookio.Pass()
}

func loadRuns(c *config.Config, sf string) []commitgate.Coverage {
	now := c.Now().UnixMilli()
	return commitgate.LoadRuns(sf, func(r commitgate.Coverage) bool { return now-r.TS < runTTL.Milliseconds() })
}

func hasConfig(repo string) bool {
	for _, n := range []string{".golangci.yml", ".golangci.yaml"} {
		if _, err := os.Stat(filepath.Join(repo, n)); err == nil {
			return true
		}
	}
	return false
}

// missing 是改了 .go、却没有一次晚于修改的 lint 覆盖到的目录（相对仓根，排序）。
func missing(ctx context.Context, c *config.Config, repo, sf string) []string {
	runs := loadRuns(c, sf)
	var miss []string
	for d, m := range commitgate.ChangedGoDirs(ctx, c, repo, true) {
		if commitgate.IsCovered(d, m, runs) {
			continue
		}
		rel, err := filepath.Rel(repo, d)
		if err != nil || rel == "" {
			rel = "."
		}
		miss = append(miss, filepath.ToSlash(rel))
	}
	sort.Strings(miss)
	return miss
}

// lintUsable：配置的 golangci-lint `--version` 能跑通。
func lintUsable(ctx context.Context, c *config.Config, bin string) bool {
	_, err := c.Runner().Run(ctx, sysexec.Cmd{Path: bin, Args: []string{"--version"}, Timeout: 10 * time.Second})
	return err == nil
}

func judge(ctx context.Context, p *hookio.Payload, c *config.Config, sf string) hookio.Result {
	cmd := p.Command()
	if !commitgate.IsCommit(cmd) || skipRe.MatchString(cmd) {
		return hookio.Pass()
	}
	raw := commitgate.RepoOf(ctx, c, p.Cwd, cmd)
	if raw == "" {
		return hookio.Pass()
	}
	repo := commitgate.Norm(raw)
	if !hasConfig(repo) {
		return hookio.Pass() // 仓自己没开这道检查
	}
	miss := missing(ctx, c, repo, sf)
	if len(miss) == 0 {
		return hookio.Pass()
	}
	bin, ok := c.Need("golangci-lint")
	if !ok {
		return hookio.Pass() // 没配 = 本钩子关闭（静默）
	}
	if !lintUsable(ctx, c, bin) {
		return hookio.Note("配置的 golangci-lint 不可执行，go-lint-guard 本次不判定\n")
	}
	return hookio.Deny(Reason(repo, bin, miss))
}

// Reason 是 deny 文案。给出的命令必须在这个仓真能跑：GOPATH 布局（源码在 <repo>/src/ 下）
// 要 cd 进 module 根、用 -c 指回仓根的配置。
func Reason(repo, bin string, miss []string) string {
	modRoot := repo
	gopath := false
	for _, d := range miss {
		if strings.HasPrefix(d, "src/") {
			gopath = true
			modRoot = filepath.Join(repo, "src", strings.Split(d, "/")[1])
			break
		}
	}
	specs := make([]string, len(miss))
	list := make([]string, len(miss))
	for i, d := range miss {
		list[i] = "      " + d
		specs[i] = "./" + d
		if gopath {
			parts := strings.Split(d, "/")
			if len(parts) > 2 {
				specs[i] = "./" + strings.Join(parts[2:], "/")
			} else {
				specs[i] = "./"
			}
		}
	}
	return "🔴 这些目录的 .go 改了，但**本会话没有一次「晚于最后一次修改」的 golangci-lint**：\n\n" +
		strings.Join(list, "\n") + "\n\n" +
		"跑一遍再提：\n" +
		"      cd " + modRoot + " && " + bin + " run -c " + filepath.Join(repo, ".golangci.yml") + " " + strings.Join(specs, " ") + "\n\n" +
		"常见问题：\n" +
		"  · 报 `unsupported version of the configuration` → 本机 golangci-lint 主版本与仓里配置格式不一致，\n" +
		"    安装与配置匹配的版本（用仓要求的 Go 版本编译）。\n" +
		"  · 报 `main module does not contain package` → 源码在子 module 里，\n" +
		"    要 cd 进 module 根再跑，配置用 -c 指回仓根\n\n" +
		"为什么本地这一遍不能省：CI 的 lint job 可能没真正生效（资源不足被杀、allow_failure 等）。\n\n" +
		"确有理由跳过（如该仓 lint 跑不起来）→ 命令前加 `SKIP_GO_LINT_GUARD=1`，\n" +
		"并在回复里跟用户说明为什么跳。\n\n" +
		"判据：rules/always-on.md §2b「跑了 ≠ 生效」；rules/always-on.md §0.5「同一形状第二次 → 升级成机械门」"
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	lintRe, ok := c.NeedRegex("lintCommandPattern", "HARNESS_LINT_COMMAND_PATTERN", "")
	if !ok || p.ToolName != "Bash" {
		return hookio.Pass()
	}
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	sf := hookio.SessionFile(dir, p.SessionID)
	if p.HookEventName == "PostToolUse" {
		return record(p, c, lintRe, sf)
	}
	return judge(ctx, p, c, sf)
}
