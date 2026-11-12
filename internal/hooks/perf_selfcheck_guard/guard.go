// Package perf_selfcheck_guard 是「新增读库/外呼就必须先量、且逐表验过索引」的机械门。
//
// 事件：PostToolUse:Bash 记录本会话跑过的取数动作；PreToolUse:Bash 在 `git commit` 时判定。
//
// 判据（链式，缺一不可）：
//
//	① diff 在非测试 Go 文件 / .sql 文件里新增了 DB 调用 / 裸 SQL / 外呼 / DB 结构变更
//	② 本会话有没有跑过取数动作：任何带 EXPLAIN 的 SQL（形态来自配置 explainPattern，没配 = 本钩子关闭），
//	   或配置 measureTools 里列的团队取数命令
//	④ 表级收窄：diff 里新 SQL 涉及的表，本会话必须对它们真的验过
//
// ①有 而 ②没有 → deny；①+② 过了、④ 有表没验 → 仍 deny。
// 另有硬门 ③：diff 里单条 SQL 的 JOIN 数 ≥3（= 4 张表起）→ 直接 deny（内容判据，与量没量无关）。
//
// 逃生门：`SKIP_PERF_SELFCHECK=<非空理由>`，比别的门紧一档：空值 / `=1` 不放行。
// fail-open：不是 git 仓 / 取不到 diff / 没有 Go·.sql 改动，一律放行。
package perf_selfcheck_guard

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/commitgate"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "perf-selfcheck-guard"

const (
	stateName = "perf-selfcheck"
	maxRuns   = 200
	runTTL    = 24 * time.Hour
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

func loadRuns(c *config.Config, sf string) []Run {
	cut := c.Now().UnixMilli() - runTTL.Milliseconds()
	return commitgate.LoadRuns(sf, func(r Run) bool { return r.TS >= cut })
}

func record(c *config.Config, m Measurer, cmd, sf string) hookio.Result {
	found := m.Of(cmd)
	if len(found) == 0 {
		return hookio.Pass()
	}
	tables := TablesOfCommand(cmd)
	if len(tables) == 0 {
		tables = nil
	}
	runs := loadRuns(c, sf)
	for _, t := range found {
		runs = append(runs, Run{Tool: t, TS: c.Now().UnixMilli(), Tables: tables})
	}
	_ = commitgate.SaveRuns(sf, runs, maxRuns)
	return hookio.Pass()
}

// diffOf 是 cwd 所在仓对 HEAD 的 diff（.go / .sql）+ 未跟踪文件拼成的 diff；不是仓 / 取不到 → ok=false。
func diffOf(ctx context.Context, c *config.Config, cwd string) (string, bool) {
	repo, err := gitx.Run(ctx, c, orDot(cwd), "rev-parse", "--show-toplevel")
	if err != nil || repo == "" {
		return "", false
	}
	diff, err := gitx.Run(ctx, c, repo, "diff", "HEAD", "--", "*.go", "*.sql")
	if err != nil {
		return "", false
	}
	if ut, err := gitx.Run(ctx, c, repo, "ls-files", "--others", "--exclude-standard", "--", "*.go", "*.sql"); err == nil {
		var files []string
		for _, f := range strings.Split(ut, "\n") {
			if f = strings.TrimSpace(f); f != "" {
				files = append(files, f)
			}
		}
		diff += SyntheticDiffOfUntracked(files, func(f string) (string, bool) {
			b, err := os.ReadFile(filepath.Join(repo, f))
			return string(b), err == nil
		})
	}
	return diff, true
}

func judge(ctx context.Context, p *hookio.Payload, c *config.Config, m Measurer, sf string) hookio.Result {
	cmd := p.Command()
	if !commitgate.IsCommit(cmd) {
		return hookio.Pass()
	}
	if reason, ok := SkipReasonOf(cmd); ok && reason != "" {
		return hookio.Pass() // 带了非空理由 → 放行
	}
	diff, ok := diffOf(ctx, c, p.Cwd)
	if !ok {
		return hookio.Pass()
	}
	if j := JoinCountOfDiff(diff); j.Count >= JoinHardLimit {
		return hookio.Deny(JoinReason(j))
	}
	hits := PerfHitsOfDiff(diff)
	if len(hits) == 0 {
		return hookio.Pass()
	}
	if runs := loadRuns(c, sf); len(runs) > 0 {
		missing := UnverifiedTables(hits, runs)
		if len(missing) == 0 {
			return hookio.Pass()
		}
		return hookio.Deny(TablesReason(missing))
	}
	return hookio.Deny(NoMeasureReason(hits, m.Tools))
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	explain, ok := c.NeedRegex("explainPattern", "HARNESS_EXPLAIN_PATTERN", "i")
	if !ok || p.ToolName != "Bash" {
		return hookio.Pass()
	}
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	m := NewMeasurer(c.StringList("measureTools", nil, "HARNESS_MEASURE_TOOLS"), explain)
	sf := hookio.SessionFile(dir, p.SessionID)
	switch p.HookEventName {
	case "PostToolUse":
		return record(c, m, p.Command(), sf)
	case "PreToolUse":
		return judge(ctx, p, c, m, sf)
	default:
		return hookio.Pass() // 其余事件不注册，不会到这里
	}
}

// JoinReason 是「超过三个表禁止 join」的 deny 文案。
func JoinReason(j JoinResult) string {
	shown := j.Lines
	if len(shown) > 5 {
		shown = shown[:5]
	}
	lines := make([]string, len(shown))
	for i, l := range shown {
		lines[i] = "        " + l
	}
	more := ""
	if len(j.Lines) > 5 {
		more = "        …另 " + strconv.Itoa(len(j.Lines)-5) + " 处"
	}
	return "🔴 超过三个表禁止 join：本次改动单条 SQL 关联超过 3 张表（最大 JOIN 数=" + strconv.Itoa(j.Count) + "）\n\n" +
		strings.Join(lines, "\n") + "\n" + more + "\n\n" +
		"这不是补一段自证能过的硬边界 —— 拆查询 / 降关联（单条 ≤3 表），拆到满足为止。\n" +
		"SKIP 只是本地放行；团队 CI 若有同源 SQL 检测，那边照样拦。\n" +
		"溯源：《阿里巴巴 Java 开发手册》【强制】+ docs/performance/checklist.md §一"
}

// TablesReason 是「有表没验」的 deny 文案。
func TablesReason(missing []string) string {
	return "🔴 本次改动新增的 DB 查询涉及这些表，但本会话没有对它们跑过 EXPLAIN / 查过索引：\n\n" +
		"        " + strings.Join(missing, "、") + "\n\n" +
		"判据（「本地不能写出那样的代码」）：写代码当下就有条件识别表、就能跑\n" +
		"EXPLAIN（测试库或只读副本）。所以 diff 里每条新 SQL 涉及的表，本会话必须已有一次\n" +
		"验证过它的索引与执行计划；没验证、或验证出全表扫 / 没索引，就不许提交。\n\n" +
		"至少补一条（任何 DB 客户端都行，SQL 里写出表名即算验过）：\n" +
		"        mysql … -e \"EXPLAIN <你的只读查询>\"\n" +
		"或用团队配置的取数命令（config: measureTools），带 --table <表>。\n\n" +
		"确有理由（这几张表上游已验过 / 不在本次改动路径）→ 必须带理由：\n" +
		"        SKIP_PERF_SELFCHECK=\"<为什么没逐表验>\" git commit …\n" +
		"写 `=1` 不放行。溯源：docs/performance/gates.md"
}

// groupHits 按分类聚合（保持首次出现的顺序）。
func groupHits(hits []Hit) ([]string, map[string][]Hit) {
	var order []string
	by := map[string][]Hit{}
	for _, h := range hits {
		if by[h.Kind] == nil {
			order = append(order, h.Kind)
		}
		by[h.Kind] = append(by[h.Kind], h)
	}
	return order, by
}

// NoMeasureReason 是「一次取数都没跑过」的 deny 文案。
func NoMeasureReason(hits []Hit, tools []string) string {
	order, by := groupHits(hits)
	blocks := make([]string, 0, len(order))
	for _, kind := range order {
		hs := by[kind]
		var ls []string
		for i, h := range hs {
			if i == 3 {
				break
			}
			ls = append(ls, "        "+h.File+":"+strconv.Itoa(h.Line)+"  "+h.Text)
		}
		more := ""
		if len(hs) > 3 {
			more = "\n        …另 " + strconv.Itoa(len(hs)-3) + " 处"
		}
		blocks = append(blocks, "      【"+kind+"】"+strconv.Itoa(len(hs))+" 处\n"+strings.Join(ls, "\n")+more)
	}
	cur := "（当前未配置）"
	if len(tools) > 0 {
		cur = "（当前：" + strings.Join(tools, " / ") + "）"
	}
	return "🔴 本次改动新增了读库 / 外呼 / DB 结构变更，但**本会话一次取数都没跑过** —— 性能自查没做。\n\n" +
		strings.Join(blocks, "\n") + "\n\n" +
		"这条和代码规范同一档。\n\n" +
		"判据是「跑出过数字」，不是「读过清单」。至少拿到这几个数再提交：\n\n" +
		"  ① **频次** —— 这条路的调用量多大？（用团队的日志 / 监控查询工具数请求量、每请求几次查库 + 耗时）\n" +
		"  ② **单次成本** —— 新查询走没走索引。同表已有的同形状查询的耗时就是最好的反证；\n" +
		"     拿不到就 EXPLAIN（任何 DB 客户端都行）\n" +
		"  ③ **增量占比** —— 新增几次查库 ÷ 既有几次；以及请求 p50 涨多少\n" +
		"  ④ **锁与超时** —— 外呼是否在锁内？超时多长＝锁最多被按住多长\n\n" +
		"本门认的「取数动作」：任何带 EXPLAIN 的 SQL，或 config 里 measureTools 列出的命令" + cur + "。\n\n" +
		"清单：`docs/performance/checklist.md`（§一 DB 分场景 · §二 调用模式硬红线\n" +
		"· §横切规则 量级先自己查）；门禁分工：`docs/performance/gates.md`\n\n" +
		"确有理由跳过（纯注释改动、上游已量过…）→ **必须带理由**：\n" +
		"      SKIP_PERF_SELFCHECK=\"<为什么不用量>\" git commit …\n" +
		"写 `=1` 不放行 —— 这个门不许被无声打开；用了要在回复里把理由告诉用户。\n\n" +
		"判据出处：docs/performance/gates.md（门禁的本地实现）\n" +
		"· dev-flow ③ 关「单测 **+ 性能**」的后半"
}
