// Package pkg_test_coverage_guard 是「改完就跑受影响包的**全量**测试」的机械门。
//
// 事件：PostToolUse:Bash 记录跑过哪些包；PreToolUse:Bash 在 `git commit` 时判定。
//
// 失败形状不是「忘了跑测试」，是「跑了、还绿了、但跑的不是全部」。判据是「有没有一次不带 -run 过滤、
// 覆盖到这个包、且发生在最后一次改这个包之后的运行」，三个条件缺一不可。
// 测试命令形态来自配置 testCommandPattern（没配 = 本钩子关闭）。
//
// 逃生门：命令里带 `SKIP_PKG_TEST_GUARD=1` 放行。
// fail-open：任何错误放行；配置的 go 不可执行时 stderr 提示一行并放行。
package pkg_test_coverage_guard

import (
	"context"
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
const Name = "pkg-test-coverage-guard"

const (
	stateName = "pkg-test-coverage"
	maxRuns   = 400
	runTTL    = 24 * time.Hour
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var (
	skipRe      = regexp.MustCompile(`SKIP_PKG_TEST_GUARD=1`)
	runFilterRe = regexp.MustCompile(`(?:^|\s)--?run(?:=(\S+)|\s+(\S+))`)
	quoteEndRe  = regexp.MustCompile(`^['"]|['"]$`)
)

// RunFilterOf 是一段 go test 的 -run 过滤值；`.` `.*` `”` 等价于不过滤 → ""。
func RunFilterOf(seg string) string {
	m := runFilterRe.FindStringSubmatch(seg)
	if m == nil {
		return ""
	}
	v := quoteEndRe.ReplaceAllString(m[1]+m[2], "")
	if v == "." || v == ".*" {
		return ""
	}
	return v
}

// Spec 是「整包跑过 go test」的覆盖口径：带 -run 过滤的段不算数；不给包参数默认 `.`。
func Spec(testRe *regexp.Regexp) commitgate.CoverageSpec {
	return commitgate.CoverageSpec{Re: testRe, Verb: "test", Default: ".",
		Skip: func(seg string) bool { return RunFilterOf(seg) != "" }}
}

func loadRuns(c *config.Config, sf string) []commitgate.Coverage {
	now := c.Now().UnixMilli()
	return commitgate.LoadRuns(sf, func(r commitgate.Coverage) bool { return now-r.TS < runTTL.Milliseconds() })
}

func record(p *hookio.Payload, c *config.Config, testRe *regexp.Regexp, sf string) hookio.Result {
	cov := commitgate.CoverageOf(Spec(testRe), p.Command(), p.Cwd)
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

func goUsable(ctx context.Context, c *config.Config, bin string) bool {
	_, err := c.Runner().Run(ctx, sysexec.Cmd{Path: bin, Args: []string{"version"}, Timeout: 10 * time.Second})
	return err == nil
}

// missingDirs 是改了 .go、却没有一次覆盖它的整包运行的目录（相对仓根，排序）。
func missingDirs(ctx context.Context, c *config.Config, repo string, runs []commitgate.Coverage) []string {
	var miss []string
	for d, m := range commitgate.ChangedGoDirs(ctx, c, repo, false) {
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

func judge(ctx context.Context, p *hookio.Payload, c *config.Config, sf string) hookio.Result {
	cmd := p.Command()
	if !commitgate.IsCommit(cmd) || skipRe.MatchString(cmd) {
		return hookio.Pass()
	}
	repo := commitgate.RepoOf(ctx, c, p.Cwd, cmd)
	if repo == "" {
		return hookio.Pass()
	}
	runs := loadRuns(c, sf)
	miss := missingDirs(ctx, c, repo, runs)
	if len(miss) == 0 {
		return hookio.Pass()
	}
	bin, ok := c.Need("go")
	if !ok {
		return hookio.Pass() // 没配 go = 本钩子关闭（静默）
	}
	if !goUsable(ctx, c, bin) {
		return hookio.Note("配置的 go 不可执行，pkg-test-coverage-guard 本次不判定\n")
	}
	return hookio.Deny(Reason(repo, bin, miss, len(runs) > 0))
}

// spec 是给出的包参数：GOPATH 布局（源码在 <repo>/src/ 下）只能用裸导入路径。
func spec(d string) string {
	if strings.HasPrefix(d, "src/") {
		return d[4:]
	}
	return "./" + d
}

// Reason 是 deny 文案。
func Reason(repo, goBin string, miss []string, ranSomething bool) string {
	specs := make([]string, len(miss))
	list := make([]string, len(miss))
	for i, d := range miss {
		specs[i] = spec(d)
		list[i] = "      " + specs[i]
	}
	why := "本会话没有记录到任何 go test 运行。"
	if ranSomething {
		why = "本会话是跑过 go test 的——但要么带了 `-run` 只跑了自己新写的用例，要么跑完之后又改了代码。"
	}
	return "🔴 这些包改了，但**本会话没有一次「不带 -run 过滤、且晚于最后一次修改」的整包 go test**：\n\n" +
		strings.Join(list, "\n") + "\n\n" + why + "\n" +
		"只跑自己新写的用例时，同一个包里被改坏的既有用例看不见；跑一次整包就能看见。\n\n" +
		"跑一次整包再提：\n" +
		"      cd " + repo + " && " + goBin + " test " + strings.Join(specs, " ") + "\n" +
		"（用 mockey 的包记得带 `-gcflags=\"all=-N -l\"`，否则是假失败——mockey-gcflags-guard 会拦）\n\n" +
		"确有理由跳过（如该包无测试、环境跑不了）→ 命令前加 `SKIP_PKG_TEST_GUARD=1`，\n" +
		"并在回复里跟用户说明为什么跳。\n\n" +
		"判据：docs/process/dev-flow.md §③；rules/always-on.md §2b「跑了 ≠ 生效」"
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	testRe, ok := c.NeedRegex("testCommandPattern", "HARNESS_TEST_COMMAND_PATTERN", "")
	if !ok || p.ToolName != "Bash" {
		return hookio.Pass()
	}
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	sf := hookio.SessionFile(dir, p.SessionID)
	switch p.HookEventName {
	case "PostToolUse":
		return record(p, c, testRe, sf)
	case "PreToolUse":
		return judge(ctx, p, c, sf)
	default:
		return hookio.Pass() // 其余事件不注册，不会到这里
	}
}
