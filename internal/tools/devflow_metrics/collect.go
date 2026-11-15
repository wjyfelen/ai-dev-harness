package devflow_metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// HookRow 是某个钩子的计数。
type HookRow struct {
	Name     string `json:"-"`
	Fired    int    `json:"fired"`
	Denied   int    `json:"denied"`
	Sessions int    `json:"sessions"`
}

// HookStats 是 ① 拦截的统计。
type HookStats struct {
	WindowDays                  float64              `json:"windowDays"`
	SessionsScanned             int                  `json:"sessionsScanned"`
	EventsAllTime               int                  `json:"eventsAllTime"`
	EventsInWindow              int                  `json:"eventsInWindow"`
	DeniesInWindow              int                  `json:"deniesInWindow"`
	FalsePositiveMarked         int                  `json:"falsePositiveMarked"`
	VerdictMarked               int                  `json:"verdictMarked"`
	FalsePositiveRateLowerBound *float64             `json:"falsePositiveRateLowerBound"`
	ByHook                      *toolutil.OrderedMap `json:"byHook"`
	rows                        []HookRow
}

var (
	// 钩子在 settings.json 里装成 `"<harness>" hook <名>`，从命令 / 报错里按这个形态取名字。
	fireGoRe = regexp.MustCompile(`\shook\s+([a-z0-9-]+)\s*$`)
	denyGoRe = regexp.MustCompile(`hook error: \[[^\]]*?\shook\s+([a-z0-9-]+)\]`)
	hookish  = regexp.MustCompile(`hook|判据|台账`)
)

func firstGroup(s string, res ...*regexp.Regexp) string {
	for _, re := range res {
		if m := re.FindStringSubmatch(s); m != nil {
			return m[1]
		}
	}
	return ""
}

type hookAcc struct {
	order []string
	by    map[string]*hookAgg
	seen  map[string]bool
	since int64
	st    *HookStats
}

type hookAgg struct {
	fired, denied int
	sessions      map[string]bool
}

func (a *hookAcc) bump(name string, deny bool, d map[string]any) {
	g := a.by[name]
	if g == nil {
		g = &hookAgg{sessions: map[string]bool{}}
		a.by[name] = g
		a.order = append(a.order, name)
	}
	if deny {
		g.denied++
	} else {
		g.fired++
	}
	if sid, _ := d["sessionId"].(string); sid != "" {
		g.sessions[sid] = true
	}
}

// line 处理会话记录里的一行。
// 🔴 钩子留痕有**两种**，只数一种会把「拦下多少次」全报成 0：
//
//	A. type=attachment 且 attachment.hookEvent 存在 —— 钩子跑过了（含只提醒的）
//	B. 带 toolDenialKind 的记录 —— 工具真被拦下了（没有 attachment）
func (a *hookAcc) line(line string) {
	isFire, isDeny := strings.Contains(line, `"hookEvent"`), strings.Contains(line, `"toolDenialKind"`)
	if !isFire && !isDeny {
		return
	}
	var d map[string]any
	if json.Unmarshal([]byte(line), &d) != nil || a.dup(d) {
		return
	}
	ts := toolutil.ParseTime(toolutil.JSString(d["timestamp"]))
	name := denyName(d)
	if isFire {
		name = fireName(d)
	}
	if name == "" {
		return
	}
	a.st.EventsAllTime++
	if ts != 0 && ts < a.since {
		return
	}
	a.st.EventsInWindow++
	if !isFire {
		a.st.DeniesInWindow++
	}
	a.bump(name, !isFire, d)
}

// dup 按 uuid 去重（同一条记录可能在多个文件里出现）。
func (a *hookAcc) dup(d map[string]any) bool {
	uuid, _ := d["uuid"].(string)
	if uuid == "" {
		return false
	}
	if a.seen[uuid] {
		return true
	}
	a.seen[uuid] = true
	return false
}

// fireName 从「钩子跑过」记录里取钩子名；没有 command（SessionStart 那类上下文注入）→ ""。
func fireName(d map[string]any) string {
	at, _ := d["attachment"].(map[string]any)
	if at == nil || !toolutil.Truthy(at["hookEvent"]) {
		return ""
	}
	return firstGroup(toolutil.JSString(at["command"]), fireGoRe)
}

// denyName 从「真被拦下」记录里认领钩子名。
// 🔴 不能要求带 `hook error` —— 有的守卫把消息原样丢回来；认不出来源的记「未识别来源」（不丢数），
// 不像钩子文本的（权限拒绝）→ ""。
func denyName(d map[string]any) string {
	txt := `""`
	if d["message"] != nil {
		txt = string(toolutil.Marshal(d["message"], 0))
	}
	if name := firstGroup(txt, denyGoRe); name != "" {
		return name
	}
	if hookish.MatchString(txt) {
		return "未识别来源"
	}
	return ""
}

func sessionFiles(root string) []string {
	var files []string
	projs, _ := os.ReadDir(root)
	for _, p := range projs {
		d := filepath.Join(root, p.Name())
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			continue
		}
		ents, _ := os.ReadDir(d)
		for _, f := range ents {
			if strings.HasSuffix(f.Name(), ".jsonl") {
				files = append(files, filepath.Join(d, f.Name()))
			}
		}
	}
	return files
}

// CollectHooks 扫会话记录目录 <root>/<项目>/*.jsonl，统计钩子跑过 / 真拦下。sinceMs 是窗口起点。
func CollectHooks(root string, sinceMs int64, days float64) *HookStats {
	files := sessionFiles(root)
	st := &HookStats{WindowDays: days, SessionsScanned: len(files)}
	a := &hookAcc{by: map[string]*hookAgg{}, seen: map[string]bool{}, since: sinceMs, st: st}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			a.line(l)
		}
	}
	for _, n := range a.order {
		g := a.by[n]
		st.rows = append(st.rows, HookRow{Name: n, Fired: g.fired, Denied: g.denied, Sessions: len(g.sessions)})
	}
	sort.SliceStable(st.rows, func(i, j int) bool {
		return st.rows[i].Fired+st.rows[i].Denied > st.rows[j].Fired+st.rows[j].Denied
	})
	st.ByHook = toolutil.NewOrderedMap()
	for _, r := range st.rows {
		st.ByHook.Set(r.Name, r)
	}
	return st
}

// AddFeedback 读 hook-feedback 的回执，算误报率下限。
// 🔴 分子只算**标注过的**误报——没标注的不计，所以这是**下限**。返回是否有任何回执。
func (st *HookStats) AddFeedback(path string, sinceMs int64) bool {
	b, _ := os.ReadFile(path)
	fp, ok := 0, 0
	for _, l := range strings.Split(string(b), "\n") {
		var r struct{ Ts, Verdict string }
		if strings.TrimSpace(l) == "" || json.Unmarshal([]byte(l), &r) != nil || toolutil.ParseTime(r.Ts) < sinceMs {
			continue
		}
		if r.Verdict == "false-positive" {
			fp++
		} else {
			ok++
		}
	}
	st.FalsePositiveMarked, st.VerdictMarked = fp, fp+ok
	if st.EventsInWindow > 0 {
		v := toolutil.Round1(float64(fp) / float64(st.EventsInWindow) * 100)
		st.FalsePositiveRateLowerBound = &v
	}
	return fp+ok > 0
}

// ── ③ 台账：失败形状库主表 ─────────────────────────────

// LedgerFile 是失败形状库。列口径：| S<n> | 形状 | 一句话判据 | 主要载体 |。
const LedgerFile = "docs/process/failure-mode-patterns.md"

var (
	candWord    = regexp.MustCompile(`钩子候选|门候选`)
	gateRe      = regexp.MustCompile("(钩子|CI 门)\\s*`|self[-_ ]?test")
	reviewRe    = regexp.MustCompile(`review\s*清单`)
	ledgerRowRe = regexp.MustCompile(`^\|\s*S\d+\s*\|`)
)

// ClassifyCarrier 归一载体（取最强的一档）：机械门 > review 清单 > 每轮注入 > 文档。
func ClassifyCarrier(raw string) string {
	c := candWord.ReplaceAllString(raw, "")
	switch {
	case gateRe.MatchString(c):
		return "机械门"
	case reviewRe.MatchString(c):
		return "review清单"
	case strings.Contains(c, "每轮注入"):
		return "每轮注入"
	case strings.Contains(c, "文档") || strings.Contains(c, "规范"):
		return "文档"
	case strings.TrimSpace(raw) != "":
		return "其它"
	}
	return "未标"
}

// Ledger 是台账统计。
type Ledger struct {
	File          string               `json:"file"`
	Patterns      int                  `json:"patterns"`
	ByExposure    *toolutil.OrderedMap `json:"byExposure"`
	Candidates    int                  `json:"candidates"`
	CannotGate    int                  `json:"cannotGate"`
	NotMechanized int                  `json:"notMechanized"`
}

// ParseLedger 解析主表；没有主表行 → nil。
// 「仍未机械化」= 没有机械门、也没写明「做不成门」的形状。
func ParseLedger(text string) *Ledger {
	l := &Ledger{File: LedgerFile, ByExposure: toolutil.NewOrderedMap()}
	for _, r := range strings.Split(text, "\n") {
		if !ledgerRowRe.MatchString(r) {
			continue
		}
		l.Patterns++
		raw := ""
		if cols := strings.Split(r, "|"); len(cols) > 4 {
			raw = strings.TrimSpace(cols[4])
		}
		ex := ClassifyCarrier(raw)
		n, _ := l.ByExposure.Get(ex)
		c, _ := n.(int)
		l.ByExposure.Set(ex, c+1)
		if strings.Contains(raw, "候选") {
			l.Candidates++
		}
		switch {
		case ex == "机械门":
		case strings.Contains(raw, "做不成门"):
			l.CannotGate++
		default:
			l.NotMechanized++
		}
	}
	if l.Patterns == 0 {
		return nil
	}
	return l
}

// ── ④ review 标记 ─────────────────────────────────────

// ReviewMarks 是已合 MR 描述里 Review-Found / Escaped 标记的统计。
type ReviewMarks struct {
	MRs          int      `json:"mrs"`
	WithMark     int      `json:"withMark"`
	Total        int      `json:"total"`
	Escaped      int      `json:"escaped"`
	EscapedMarks int      `json:"escapedMarks"`
	Coverage     float64  `json:"coverage"`
	Rate         *float64 `json:"rate"`
}

// CoverageMin 是标记覆盖率下限：低于它不算逃逸率（没有 Escaped 标记分不清「真没漏」与「漏了没人记」）。
const CoverageMin = 0.8

var (
	foundRe   = regexp.MustCompile(`(?i)Review-Found:\s*(\d+)`)
	escapedRe = regexp.MustCompile(`(?i)Escaped:\s*(\d+)`)
)

// AddMR 累加一个已合 MR 的描述。
func (r *ReviewMarks) AddMR(desc string) {
	r.MRs++
	if m := foundRe.FindStringSubmatch(desc); m != nil {
		r.WithMark++
		r.Total += atoi(m[1])
	}
	if m := escapedRe.FindStringSubmatch(desc); m != nil {
		r.EscapedMarks++
		r.Escaped += atoi(m[1])
	}
}

// Finish 算覆盖率与逃逸率。
func (r *ReviewMarks) Finish() {
	cov := 0.0
	if r.MRs > 0 {
		cov = float64(r.WithMark) / float64(r.MRs)
	}
	r.Coverage = toolutil.Round1(cov * 100)
	if cov >= CoverageMin && r.Total+r.Escaped > 0 {
		v := toolutil.Round1(float64(r.Escaped) / float64(r.Total+r.Escaped) * 100)
		r.Rate = &v
	}
}

func atoi(s string) int {
	n := 0
	for _, ch := range s {
		n = n*10 + int(ch-'0')
	}
	return n
}
