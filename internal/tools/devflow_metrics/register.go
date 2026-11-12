// Package devflow_metrics：体系健康度度量：把「这套东西到底有没有用」变成可复算的数字。
//
// 🔴 **数据源里没有的，一律标「无数据」并写清楚缺什么**——不用估算填格子。
//
// 数据源，全部只读：
//
//	① 拦截      会话记录目录（sessionLogDir）<项目>/*.jsonl 里的钩子跑过 / 真被拦下两类记录
//	② 规则总量  规范仓 rules/ 与 docs/ 的 md 份数与行数、钩子数、工具数、skill 数（读 git ref，不读工作区）
//	③ 台账      失败形状库 docs/process/failure-mode-patterns.md 主表：形状数、载体分布、仍未机械化的条数
//	④ review    已合 MR 描述里的 `Review-Found: N` / `Escaped: N` 标记（要配 GitLab）
//
// 配置（与钩子同一套；没配的那一项标「无数据」并跳过）：HARNESS_HOME（规范仓根，默认当前目录）、
// git、stateDir（报告落盘）、sessionLogDir、gitlab.url + token + HARNESS_METRICS_GITLAB_PROJECTS（逗号分隔）、
// HARNESS_METRICS_SINK_CMD / HARNESS_CMD_METRICS_SINK / commands.metrics-sink（指标落地命令，sh -c，一行 JSON 走 stdin）。
//
// 退出码：0 正常 / 2 = 指标落地命令失败（工具自己没做成）。
package devflow_metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "devflow-metrics"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "体系健康度：钩子拦截、规则总量、失败形状库载体分布、review 标记；测不了的显式列出", Status: registry.Implemented,
		Describe: map[string]any{
			"tool":      Name,
			"purpose":   "汇总研发体系健康度：钩子拦截、规则总量、台账收敛、review 标记；缺的数据显式标无数据。",
			"usage":     "harness tool devflow-metrics [--days N] [--ref <ref>] [--json]（配置见文件头）",
			"request":   map[string]any{"required": []string{}, "optional": []string{"--days（拦截统计窗口，默认 30）", "--ref", "--json"}},
			"response":  map[string]any{"fields": []string{"四组指标 + 无数据清单 + 报告文件路径"}},
			"read_only": false, "confirmation_required": false,
			"side_effects": "配了 stateDir 才写报告文件；配了指标落地命令才把一行 JSON 交给它",
		},
		Run: run,
	})
}

// RuleVolume 是 ② 规则总量（分母）。
type RuleVolume struct {
	MdFiles int    `json:"mdFiles"`
	MdLines int    `json:"mdLines"`
	AllMd   int    `json:"allMd"`
	Hooks   int    `json:"hooks"`
	Tools   int    `json:"tools"`
	Skills  int    `json:"skills"`
	Ref     string `json:"ref"`
}

// Ratio 是规则 / 拦截比。
type Ratio struct {
	RulesPerBlock *float64 `json:"rulesPerBlock"`
	Note          string   `json:"note"`
}

// Metrics 是一次度量（JSON 键序固定）。
type Metrics struct {
	Date       string       `json:"date"`
	WindowDays float64      `json:"windowDays"`
	Ref        string       `json:"ref"`
	Hooks      *HookStats   `json:"hooks"`
	Rules      *RuleVolume  `json:"rules"`
	Ledger     *Ledger      `json:"ledger"`
	Review     *ReviewMarks `json:"review"`
	Ratio      *Ratio       `json:"ratio,omitempty"`
	NoData     []string     `json:"noData"`
}

type collector struct {
	ctx    context.Context
	c      *config.Config
	repo   string
	ref    string
	days   float64
	since  int64
	noData []string
}

func (m *collector) miss(s string) { m.noData = append(m.noData, s) }

func (m *collector) git(args ...string) (string, error) {
	return toolutil.Git(m.ctx, m.c, m.repo, 60*time.Second, args...)
}

// 🔴 仓库类数据一律读 git ref 的 blob，不读工作区（工作副本可能停在别的分支上）。
func (m *collector) resolveRef(arg string) string {
	if arg != "" {
		return arg
	}
	rr := toolutil.RemoteRef(m.ctx, m.c, m.repo)
	if rr == "" || m.c.Cmd("git") == "" {
		return "HEAD"
	}
	_, _ = m.git("fetch", "-q", m.c.GitRemoteOrEmpty())
	if _, err := m.git("rev-parse", "--verify", "--quiet", rr); err != nil {
		return "HEAD"
	}
	return rr
}

// lsRef 列 ref 下匹配 re 的文件；取不到 → nil, false。
func (m *collector) lsRef(re *regexp.Regexp) ([]string, bool) {
	out, err := m.git("ls-tree", "-r", "--name-only", m.ref)
	if err != nil {
		return nil, false
	}
	var files []string
	for _, f := range strings.Split(out, "\n") {
		if f != "" && re.MatchString(f) {
			files = append(files, f)
		}
	}
	return files, true
}

func (m *collector) showRef(file string) (string, bool) {
	out, err := m.git("show", m.ref+":"+file)
	return out, err == nil
}

func (m *collector) hookStats() *HookStats {
	root := m.c.SessionLogDir()
	if root == "" {
		m.miss("钩子拦截：未配置会话记录目录（HARNESS_SESSION_LOG_DIR / sessionLogDir），跳过")
		return nil
	}
	if _, err := os.Stat(root); err != nil {
		m.miss("钩子拦截：会话记录目录不存在 " + root)
		return nil
	}
	st := CollectHooks(root, m.since, m.days)
	// 误报率：回执由 hook-feedback 记（人打的）。stateDir 未配置时拼出的是相对路径（读不到 = 没有回执）。
	if !st.AddFeedback(filepath.Join(m.c.StateBase(), "hook-feedback", "feedback.jsonl"), m.since) {
		m.miss("误报率：一条回执都没有。误报了就 `harness tool hook-feedback --hook <名> --false-positive --why <理由>` 记一笔——" +
			"不记的话这个数永远是 0，而 0 是假的")
	}
	return st
}

var (
	mdRe    = regexp.MustCompile(`\.md$`)
	specRe  = regexp.MustCompile(`^(rules|docs)/`)
	anyRe   = regexp.MustCompile(`.`)
	lineCnt = func(s string) int { return len(strings.Split(s, "\n")) }
)

// ruleVolume：规则在涨而拦截不涨 = 在积累负债。「规范」只数 rules/ 与 docs/。
func (m *collector) ruleVolume() *RuleVolume {
	files, ok := m.lsRef(mdRe)
	if !ok {
		m.miss(fmt.Sprintf("规则总量：读不到 %s 的 %s（还没有提交？）", m.repo, m.ref))
		return nil
	}
	v := &RuleVolume{AllMd: len(files), Ref: m.ref}
	skills := map[string]bool{}
	for _, f := range files {
		if specRe.MatchString(f) {
			v.MdFiles++
			if t, ok := m.showRef(f); ok {
				v.MdLines += lineCnt(t)
			}
		}
		// skills/README.md 不是 skill——只认 skills/<名>/... 这种带子目录的
		if parts := strings.Split(f, "/"); strings.HasPrefix(f, "skills/") && len(parts) > 2 {
			skills[parts[1]] = true
		}
	}
	all, _ := m.lsRef(anyRe)
	v.Hooks, v.Tools, v.Skills = CountUnits(all, "hooks"), CountUnits(all, "tools"), len(skills)
	return v
}

var unitGoRe = map[string]*regexp.Regexp{
	"hooks": regexp.MustCompile(`^internal/hooks/([a-z0-9_]+)/[^/]+\.go$`),
	"tools": regexp.MustCompile(`^internal/tools/([a-z0-9_]+)/[^/]+\.go$`),
}

// CountUnits 数某个 ref 上的钩子 / 工具个数：按 internal/<kind>/<包>/ 数包（汇总包 all 不算）。
func CountUnits(files []string, kind string) int {
	pkgs := map[string]bool{}
	for _, f := range files {
		if m := unitGoRe[kind].FindStringSubmatch(f); m != nil && m[1] != "all" {
			pkgs[m[1]] = true
		}
	}
	return len(pkgs)
}

func (m *collector) ledger() *Ledger {
	text, ok := m.showRef(LedgerFile)
	if !ok {
		m.miss(fmt.Sprintf("台账：%s 上读不到 %s", m.ref, LedgerFile))
		return nil
	}
	l := ParseLedger(text)
	if l == nil {
		m.miss("台账：" + LedgerFile + " 里没有「| S<n> | 形状 | 判据 | 主要载体 |」形状的主表行，格式对不上，不猜列")
		return nil
	}
	m.miss("台账复发率：" + LedgerFile + " 只按形状归类、不记每个形状发生了几次，算不了")
	return l
}

// reviewFound：🔴 带 token 的请求一律走 internal/gitlab（只许 https、不跟跳转、token 只进请求头）。
func (m *collector) reviewFound() *ReviewMarks {
	cl := gitlab.New(m.c, gitlab.Options{Tag: Name})
	var projects []string
	for _, p := range strings.Split(m.c.Env("HARNESS_METRICS_GITLAB_PROJECTS"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			projects = append(projects, p)
		}
	}
	if !cl.Configured() || len(projects) == 0 {
		return nil
	}
	sinceISO := toolutil.ISOTime(time.UnixMilli(m.since))
	r := &ReviewMarks{}
	for _, p := range projects {
		resp := cl.GetJSON(m.ctx, "/projects/"+toolutil.EncodeURIComponent(p)+"/merge_requests?state=merged&updated_after="+
			toolutil.EncodeURIComponent(sinceISO)+"&per_page=100")
		var arr []struct {
			Description any `json:"description"`
		}
		if !resp.OK || json.Unmarshal(resp.Data, &arr) != nil {
			continue
		}
		for _, x := range arr {
			r.AddMR(toolutil.JSString(x.Description))
		}
	}
	r.Finish()
	return r
}

// Collect 跑完四组度量。
func Collect(ctx context.Context, c *config.Config, days float64, refArg string) Metrics {
	m := &collector{ctx: ctx, c: c, repo: toolutil.RepoRoot(c), days: days}
	m.since = c.Now().UnixMilli() - int64(days*86400000)
	if c.Cmd("git") == "" {
		m.miss("规则总量 / 台账：未配置 git（HARNESS_CMD_GIT / commands.git），跳过")
	}
	m.ref = m.resolveRef(refArg)
	out := Metrics{Date: c.Now().UTC().Format("2006-01-02"), WindowDays: days, Ref: m.ref}
	out.Hooks, out.Rules, out.Ledger = m.hookStats(), m.ruleVolume(), m.ledger()
	out.Review = m.reviewFound()
	if out.Review == nil || out.Review.WithMark == 0 {
		why := "未配置 gitlab.url / GITLAB_TOKEN / HARNESS_METRICS_GITLAB_PROJECTS，跳过"
		if out.Review != nil {
			why = fmt.Sprintf("窗口内 %d 个已合 MR，0 个带 `Review-Found: N` 标记", out.Review.MRs)
		}
		m.miss("review 抓 bug 数：" + why + " —— 约定见 dev-flow ②关")
	}
	if out.Rules != nil && out.Hooks != nil {
		out.Ratio = &Ratio{Note: "规则条目数 ÷ 窗口内钩子事件数。单期无意义，看的是它逐期变大还是变小"}
		if out.Hooks.EventsInWindow > 0 {
			v := math.Round(float64(out.Rules.MdFiles+out.Rules.Hooks)/float64(out.Hooks.EventsInWindow)*100) / 100
			out.Ratio.RulesPerBlock = &v
		}
	}
	out.NoData = append([]string{}, m.noData...)
	return out
}

func run(e *registry.Env) int {
	c := e.Config
	days, _ := strconv.ParseFloat(toolutil.Val(e.Args, "--days", "30"), 64)
	if days == 0 {
		days = 30
	}
	m := Collect(e.Ctx, c, days, toolutil.Val(e.Args, "--ref", ""))
	if toolutil.Has(e.Args, "--json") {
		toolutil.PrintJSON(e.Stdout, m)
		return 0
	}
	report := Render(m)
	fmt.Fprintln(e.Stdout, report)
	if base := c.StateBase(); base != "" {
		dir := filepath.Join(base, Name)
		rp := filepath.Join(dir, "metrics-"+m.Date+".md")
		if err := os.MkdirAll(dir, 0o700); err == nil && os.WriteFile(rp, []byte(report), 0o600) == nil {
			fmt.Fprintf(e.Stdout, "\n[metrics] 报告：%s\n", rp)
		}
	} else {
		toolutil.Skip(e.Stderr, "stateDir（HARNESS_STATE_DIR），报告不落盘")
	}
	return sink(e, m)
}

// sink 把一行指标交给落地命令（没配 = 不发）。🔴 跑了 ≠ 写进去了：落地命令必须以退出码表达成败。
func sink(e *registry.Env, m Metrics) int {
	cmd := e.Config.ShellCmd("metrics-sink", "HARNESS_METRICS_SINK_CMD")
	if cmd == "" {
		return 0
	}
	row := sinkRow(m)
	r := toolutil.Shell(e.Ctx, e.Config, cmd, append(toolutil.Marshal(row, 0), '\n'), 60*time.Second)
	if r.Code == 0 {
		fmt.Fprintln(e.Stdout, "[metrics] 已交给指标落地命令（退出码 0）")
		return 0
	}
	fmt.Fprintf(e.Stdout, "🔴 [metrics] 指标落地命令失败（退出码 %d）：%s\n", r.Code, toolutil.Clip(r.Stderr, 300))
	return 2
}

type row struct {
	Date           string `json:"date"`
	HookEvents     int    `json:"hook_events"`
	HookDenies     int    `json:"hook_denies"`
	RuleDocs       int    `json:"rule_docs"`
	Hooks          int    `json:"hooks"`
	LedgerPatterns int    `json:"ledger_patterns"`
	NotMechanized  int    `json:"not_mechanized"`
}

func sinkRow(m Metrics) row {
	r := row{Date: m.Date}
	if m.Hooks != nil {
		r.HookEvents, r.HookDenies = m.Hooks.EventsInWindow, m.Hooks.DeniesInWindow
	}
	if m.Rules != nil {
		r.RuleDocs, r.Hooks = m.Rules.MdFiles, m.Rules.Hooks
	}
	if m.Ledger != nil {
		r.LedgerPatterns, r.NotMechanized = m.Ledger.Patterns, m.Ledger.NotMechanized
	}
	return r
}
