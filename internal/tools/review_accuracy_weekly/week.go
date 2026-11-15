package review_accuracy_weekly

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// keepWeeks 是周产物目录的保留周数。
const keepWeeks = 12

// AgentResult 是一次 agent CLI 调用的结果（status 是退出码；起不来 / 超时 = -1）。
type AgentResult struct {
	Status int
	Stdout string
}

// DiffDeps 是 review-code-diff 的两个入口。
type DiffDeps struct {
	Resolve func(repo, ts string, shas []string, branch string) (status, reviewSha, finalSha string)
	DiffAt  func(repo, file string, line float64, section, from, to string) string
}

// Deps 是编排器的全部外部依赖（测试全部注入假实现）。
type Deps struct {
	Extract      func(out string, days int) error
	ReadRepoFile func(spec string) (string, bool)
	Diff         DiffDeps
	// GitLab 返回解出来的 JSON（无回包 = nil）；未接入 / 网络失败 → error（整周按运行异常处理）。
	GitLab       func(method, path string, body any) (any, error)
	Notify       func(text string)
	Now          func() time.Time
	Sleep        func(time.Duration)
	Rand         func() float64
	Claude       func(prompt string, timeout time.Duration) AgentResult
	ReviewClaude func(prompt string, timeout time.Duration) AgentResult
}

// Opts 是一周的运行参数。
type Opts struct {
	StateRoot, Project, RepoDir, Remote, BaseBranch string
	Days                                            int
	DryRun, Calibrate                               bool
	MemoryFiles                                     []string
}

// MR 是本周开出的改进 MR。
type MR struct {
	IID    any    `json:"iid"`
	URL    any    `json:"url"`
	Branch string `json:"branch"`
}

// Result 是一周的结局（stdout 一行 JSON）。
type Result struct {
	Outcome     string           `json:"outcome"`
	Week        string           `json:"week"`
	Dir         string           `json:"dir"`
	Reasons     []string         `json:"reasons"`
	Calibration string           `json:"calibration,omitempty"`
	Stats       *reviewacc.Stats `json:"stats,omitempty"`
	MR          *MR              `json:"mr,omitempty"`
	Pipeline    string           `json:"pipeline,omitempty"`
	PipelineSha any              `json:"pipelineSha,omitempty"`
}

var weekDirRe = regexp.MustCompile(`^(\d{4})-W(\d{2})$`)

// prune 删超过 12 周的周目录。
func prune(root string, now time.Time) {
	cur := strings.Split(reviewacc.IsoWeek(now), "-W")
	cy, _ := strconv.Atoi(cur[0])
	cw, _ := strconv.Atoi(cur[1])
	ents, _ := os.ReadDir(root)
	for _, d := range ents {
		m := weekDirRe.FindStringSubmatch(d.Name())
		if m == nil {
			continue
		}
		y, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if (cy-y)*52+(cw-w) > keepWeeks {
			_ = os.RemoveAll(filepath.Join(root, d.Name()))
		}
	}
}

// readJSONL 读 jsonl；文件读不到 / 某行坏 → nil, false。
func readJSONL(f string) ([]map[string]any, bool) {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, false
	}
	out := []map[string]any{}
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) != nil {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}

func writeJSONL(f string, rows []map[string]any) error {
	var b strings.Builder
	for _, x := range rows {
		b.Write(toolutil.Marshal(x, 0))
		b.WriteByte('\n')
	}
	return os.WriteFile(f, []byte(b.String()), 0o600)
}

type week struct {
	d          Deps
	o          Opts
	now        time.Time
	res        *Result
	ex, lab    string
	sf, branch string
	proj       string
	labels     []map[string]any
	stats      reviewacc.Stats
}

// say 通知：dry-run 与 calibrate 都是「只写本地供人工核对」的模式，一律不对外发。
func (w *week) say(t string) {
	if !w.o.DryRun && !w.o.Calibrate {
		w.d.Notify(t)
	}
}

func (w *week) fail(reason, msg string) *Result {
	if reason != "" {
		w.res.Reasons = append(w.res.Reasons, reason)
	}
	w.say(msg)
	return w.res
}

// RunWeek 跑一周：提取 → 打标签 → git 比对 → 统计 →（校准 / 试跑到此为止）→ 起草 → 开 MR → 复核 → 轮询流水线 → 通知。
// 🔴 不信退出码信产物；🔴 不合并任何 MR。返回 error = 运行异常（GitLab 不可用等），由调用方兜底通知。
func RunWeek(d Deps, o Opts) (*Result, error) {
	if d.Rand == nil {
		d.Rand = rand.Float64
	}
	if d.ReviewClaude == nil {
		d.ReviewClaude = d.Claude
	}
	now := d.Now()
	wk := reviewacc.IsoWeek(now)
	dir := filepath.Join(o.StateRoot, wk)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	prune(o.StateRoot, now)
	w := &week{d: d, o: o, now: now, res: &Result{Outcome: "failed", Week: wk, Dir: dir, Reasons: []string{}},
		ex: filepath.Join(dir, "extract.jsonl"), lab: filepath.Join(dir, "labels.jsonl"), sf: filepath.Join(dir, "stats.json"),
		branch: "auto/review-accuracy-" + wk, proj: toolutil.EncodeURIComponent(o.Project)}
	if r, done, err := w.prepare(); done || err != nil {
		return r, err
	}
	if o.DryRun || o.Calibrate {
		w.res.Outcome, w.res.Stats = "no-improvement", &w.stats
		return w.res, nil
	}
	return w.publish()
}

// prepare 是 1~4 步与校准表；done=true 表示本周到此为止。
func (w *week) prepare() (*Result, bool, error) {
	recs, ok := w.extract()
	if !ok {
		return w.res, true, nil
	}
	if !w.label() {
		return w.res, true, nil
	}
	w.compare(recs)
	if err := writeJSONL(w.lab, w.labels); err != nil {
		return nil, true, err
	}
	if err := w.computeStats(); err != nil {
		return nil, true, err
	}
	if w.o.Calibrate {
		if err := w.calibrate(); err != nil {
			return nil, true, err
		}
	}
	return nil, false, nil
}

// 1. 提取（只清本腿自己的产物，不清整周目录——calibration.md 等人工产物同周保留）
func (w *week) extract() (map[string]map[string]any, bool) {
	_ = os.Remove(w.ex)
	_ = w.d.Extract(w.ex, w.o.Days)
	recs, ok := readJSONL(w.ex)
	if !ok {
		w.fail("extract.jsonl 读不到", fmt.Sprintf("🔴 review 准确率 %s：提取失败", w.res.Week))
		return nil, false
	}
	if len(recs) == 0 {
		w.res.Outcome = "no-data"
		w.say(fmt.Sprintf("review 准确率 %s：本周无 review 数据（时间窗 %d 天内没有 Agent 调用）", w.res.Week, w.o.Days))
		return nil, false
	}
	byID := map[string]map[string]any{}
	for _, r := range recs {
		byID[toolutil.JSString(r["id"])] = r
	}
	return byID, true
}

// 2. 打标签
func (w *week) label() bool {
	_ = os.Remove(w.lab)
	lr := w.d.Claude(reviewacc.LabelPrompt(reviewacc.LabelOpts{ExtractFile: w.ex, OutFile: w.lab, Doc: reviewacc.DOC}), time.Hour)
	labels, ok := readJSONL(w.lab)
	if !ok || len(labels) == 0 {
		w.fail(fmt.Sprintf("打标签腿没写出 labels（退出码 %d）", lr.Status), fmt.Sprintf("🔴 review 准确率 %s：打标签失败，见 %s", w.res.Week, w.res.Dir))
		return false
	}
	w.labels = labels
	return true
}

func strOf(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func stringsOf(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, toolutil.JSString(x))
	}
	return out
}

// lineOf 把 line 转成数字，转不了 → 没有：labels.jsonl 的 line 可能是字符串。
func lineOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f
		}
	}
	return 0
}

// 3. git 比对（脱敏必须先于 continue：file:null / item:-1 的证据同样可能带凭证或超长原文）
func (w *week) compare(byID map[string]map[string]any) {
	for _, x := range w.labels {
		if reviewacc.IsSummary(x) {
			delete(x, "diffStatus")
			continue
		}
		for _, k := range []string{"evidence", "text"} {
			if toolutil.Truthy(x[k]) {
				x[k] = reviewacc.Quote(toolutil.JSString(x[k]))
			}
		}
		x["diffStatus"] = w.diffStatus(x, byID)
	}
}

func (w *week) diffStatus(x map[string]any, byID map[string]map[string]any) string {
	if !toolutil.Truthy(x["file"]) {
		return "ref_unresolved"
	}
	rec := byID[toolutil.JSString(x["reviewId"])]
	anchors, _ := rec["anchors"].(map[string]any)
	repo := strOf(anchors, "repo")
	if repo == "" {
		return "ref_unresolved"
	}
	st, from, to := w.d.Diff.Resolve(repo, strOf(rec, "ts"), stringsOf(rec["shas"]), strOf(anchors, "branch"))
	if st != "ok" {
		return "ref_unresolved"
	}
	section := ""
	if toolutil.Truthy(x["section"]) {
		section = toolutil.JSString(x["section"])
	}
	return w.d.Diff.DiffAt(repo, toolutil.JSString(x["file"]), lineOf(x["line"]), section, from, to)
}

func (w *week) statsOf(back int) *reviewacc.PrevStats {
	p := filepath.Join(w.o.StateRoot, reviewacc.IsoWeek(w.now.Add(-time.Duration(back)*7*24*time.Hour)), "stats.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var s reviewacc.PrevStats
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	return &s
}

// 4. 统计
func (w *week) computeStats() error {
	w.stats = reviewacc.ComputeStats(w.labels, w.statsOf(1))
	_ = os.Remove(w.sf)
	return os.WriteFile(w.sf, toolutil.Marshal(w.stats, 2), 0o600)
}

// cell 转义 md 表格单元：意见原文 / 依据可能含 `|` 或换行，不转义会把表格行拆断。
func cell(v any) string {
	return strings.ReplaceAll(strings.ReplaceAll(toolutil.JSString(v), "|", `\|`), "\n", " ")
}

// calibrate 写 20 条 Fisher-Yates 无偏抽样的校准表；🔴 不覆盖已存在的 calibration.md（可能是人工正在填的表）。
func (w *week) calibrate() error {
	var pool []map[string]any
	for _, x := range w.labels {
		if !reviewacc.IsSummary(x) {
			pool = append(pool, x)
		}
	}
	pick := reviewacc.Shuffle(pool, w.d.Rand)
	if len(pick) > 20 {
		pick = pick[:20]
	}
	rows := []string{"| # | 意见原文 | 模型判定 | 依据 | 错误类型 | 人工结论 |", "|---|---|---|---|---|---|"}
	for i, x := range pick {
		rows = append(rows, fmt.Sprintf("| %d | %s | %s | %s | %s |  |", i+1, cell(x["text"]), cell(x["verdict"]), cell(x["evidence"]), cell(x["errorType"])))
	}
	out := filepath.Join(w.res.Dir, "calibration.md")
	if _, err := os.Stat(out); err == nil {
		out = filepath.Join(w.res.Dir, "calibration-"+w.d.Now().UTC().Format("150405")+".md")
	}
	w.res.Calibration = out
	return os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o600)
}

var errNotArray = errors.New("GitLab 回包不是数组")

func asArray(v any) ([]map[string]any, error) {
	if v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, errNotArray
	}
	out := make([]map[string]any, 0, len(arr))
	for _, x := range arr {
		m, _ := x.(map[string]any)
		out = append(out, m)
	}
	return out, nil
}

func asObject(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}
