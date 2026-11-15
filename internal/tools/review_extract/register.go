// Package review_extract：工具①：从本机会话记录里列出全部 Agent 调用并配上报告。
//
// 只读、不调模型、不联网；同一输入输出恒定。**不判是不是 review**（归编排层）。
// 输入：本机 agent 会话记录目录（`--dir`，或配置 HARNESS_SESSION_LOG_DIR / sessionLogDir；
// 目录结构为 <目录>/<项目>/*.jsonl 与 <会话>/subagents/）。两者都没给 → 打印「⏭ 未配置，跳过」exit 0。
// 不调用 git，也不需要任何外部命令。
package review_extract

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "review-extract"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "review 准确率 ①：从本机会话记录列出全部 Agent 调用、报告与后续对话窗口", Status: registry.Implemented,
		Describe: map[string]any{
			"tool": Name, "purpose": "从本机会话记录列出全部 Agent 调用并配上报告与后续对话窗口",
			"usage":    "harness tool review-extract [--days 7] [--dir <会话记录目录，默认取配置 sessionLogDir>] [--out <file>]",
			"response": map[string]any{"format": "jsonl，每行一条 ExtractRecord（字段见 internal/reviewacc.ExtractRecord）"},
		},
		Run: run,
	})
}

// windowTurns 是报告之后收进窗口的对话条数上限。
const windowTurns = 30

type obj = map[string]any

func get(o obj, k string) obj { m, _ := o[k].(map[string]any); return m }
func str(o obj, k string) string {
	s, _ := o[k].(string)
	return s
}

// strPtr：非空字符串 → 指针，否则 nil。
func strPtr(o obj, k string) *string {
	if s := str(o, k); s != "" {
		return &s
	}
	return nil
}

func textOf(c any) string {
	switch x := c.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			parts = append(parts, itemText(it))
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func itemText(it any) string {
	if s, ok := it.(string); ok {
		return s
	}
	m, _ := it.(map[string]any)
	switch str(m, "type") {
	case "text":
		return str(m, "text")
	case "tool_result":
		return toolResultText(m["content"])
	}
	return ""
}

func toolResultText(c any) string {
	switch x := c.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, y := range x {
			ym, _ := y.(map[string]any)
			b.WriteString(str(ym, "text"))
		}
		return b.String()
	}
	return ""
}

func contentItems(o obj) []obj {
	arr, _ := get(o, "message")["content"].([]any)
	out := make([]obj, 0, len(arr))
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func roleOf(o obj) string {
	if r := str(get(o, "message"), "role"); r != "" {
		return r
	}
	return str(o, "type")
}

var (
	shaRe   = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	hexLtr  = regexp.MustCompile(`[a-f]`)
	digit   = regexp.MustCompile(`\d`)
	mrRe    = regexp.MustCompile(`https?://\S+?/(?:merge_requests|pull)/\d+`)
	gitRe   = regexp.MustCompile(`git (commit|push)`)
	taskRe  = regexp.MustCompile(`<task-id>([^<]+)</task-id>`)
	resultR = regexp.MustCompile(`(?s)<result>(.*?)</result>`)
)

// addShas 收「像 sha」的串（7~40 位十六进制，且同时含字母与数字），去重保序。
func addShas(dst []string, text string) []string {
	for _, s := range shaRe.FindAllString(text, -1) {
		if hexLtr.MatchString(s) && digit.MatchString(s) && !contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func subagentReport(dir, agentID string) *string {
	if dir == "" || agentID == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "agent-"+agentID+".jsonl"))
	if err != nil {
		return nil
	}
	ls := strings.Split(string(b), "\n")
	for i := len(ls) - 1; i >= 0; i-- {
		if ls[i] == "" {
			continue
		}
		var o obj
		if json.Unmarshal([]byte(ls[i]), &o) != nil {
			return nil // 坏行 → 整个兜底放弃
		}
		if roleOf(o) == "assistant" {
			if t := strings.TrimSpace(textOf(get(o, "message")["content"])); t != "" {
				return &t
			}
		}
	}
	return nil
}

type extractor struct {
	lines   []obj
	order   []string
	seen    map[string]*reviewacc.ExtractRecord
	idxOf   map[string]int
	byAgent map[string]string
	agents  []string
}

func newRecord(o, x obj) *reviewacc.ExtractRecord {
	in := get(x, "input")
	prompt := toolutil.JSString(in["prompt"])
	// spec §五「对话里出现过的 sha 优先」：先扫 Agent 调用自己的完整 prompt（不在 clip 后的版本上扫）
	var sub any
	if toolutil.Truthy(in["subagent_type"]) {
		sub = in["subagent_type"]
	}
	return &reviewacc.ExtractRecord{
		ID: str(x, "id"), Session: strPtr(o, "sessionId"), Ts: strPtr(o, "timestamp"), Cwd: strPtr(o, "cwd"), GitBranch: strPtr(o, "gitBranch"),
		Description: toolutil.JSString(in["description"]), SubagentType: sub, Prompt: toolutil.Clip(prompt, 2000),
		ReportSource: "none", Window: []reviewacc.WindowTurn{}, GitEvents: []reviewacc.GitEvent{}, MrUrls: []string{},
		Shas: addShas([]string{}, prompt), Anchors: reviewacc.Anchors{Repo: strPtr(o, "cwd"), Branch: strPtr(o, "gitBranch")},
	}
}

func (e *extractor) setReport(rec *reviewacc.ExtractRecord, report, source string, i int) {
	rec.Report, rec.ReportSource = &report, source
	if i >= 0 {
		e.idxOf[rec.ID] = i
	}
}

func (e *extractor) onItem(o, x obj, i int) {
	switch str(x, "type") {
	case "tool_use":
		if id := str(x, "id"); str(x, "name") == "Agent" && e.seen[id] == nil {
			e.seen[id] = newRecord(o, x)
			e.order = append(e.order, id)
			e.idxOf[id] = i
		}
	case "tool_result":
		rec := e.seen[str(x, "tool_use_id")]
		if rec == nil {
			return
		}
		if tur := get(o, "toolUseResult"); str(tur, "status") == "async_launched" {
			aid := str(tur, "agentId")
			if _, ok := e.byAgent[aid]; !ok {
				e.agents = append(e.agents, aid)
			}
			e.byAgent[aid] = rec.ID
			e.idxOf[rec.ID] = i
		} else if rec.ReportSource == "none" {
			e.setReport(rec, textOf([]any{x}), "sync", i)
		}
	}
}

func (e *extractor) onLine(o obj, i int) {
	for _, x := range contentItems(o) {
		e.onItem(o, x, i)
	}
	if org := get(o, "origin"); str(org, "kind") == "peer" {
		e.reportFor(str(org, "from"), toolutil.JSString(org["body"]), "handback", i)
	}
	t := textOf(get(o, "message")["content"])
	if !strings.Contains(t, "<task-notification>") {
		return
	}
	aid, res := taskRe.FindStringSubmatch(t), resultR.FindStringSubmatch(t)
	if aid != nil && res != nil && res[1] != "" {
		e.reportFor(aid[1], strings.TrimSpace(res[1]), "notification", i)
	}
}

// reportFor 给异步启动的 agent 记报告（只认第一份）。
func (e *extractor) reportFor(agentID, report, source string, i int) {
	if tid, ok := e.byAgent[agentID]; ok && e.seen[tid].ReportSource == "none" {
		e.setReport(e.seen[tid], report, source, i)
	}
}

func (e *extractor) fromSubagents(dir string) {
	for _, aid := range e.agents {
		if rec := e.seen[e.byAgent[aid]]; rec.ReportSource == "none" {
			if r := subagentReport(dir, aid); r != nil {
				e.setReport(rec, *r, "subagents", -1)
			}
		}
	}
	if dir == "" {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, f := range ents {
		n := f.Name()
		if !strings.HasPrefix(n, "agent-") || !strings.HasSuffix(n, ".meta.json") {
			continue
		}
		e.fromMeta(dir, n)
	}
}

func (e *extractor) fromMeta(dir, n string) {
	var m obj
	b, err := os.ReadFile(filepath.Join(dir, n))
	if err != nil || json.Unmarshal(b, &m) != nil {
		return
	}
	tid, aid := str(m, "toolUseId"), strings.TrimSuffix(strings.TrimPrefix(n, "agent-"), ".meta.json")
	rec := e.seen[tid]
	if _, async := e.byAgent[aid]; tid == "" || rec == nil || async || rec.ReportSource != "none" {
		return
	}
	if r := subagentReport(dir, aid); r != nil {
		e.setReport(rec, *r, "subagents", -1)
	}
}

func (e *extractor) fillWindow(rec *reviewacc.ExtractRecord) {
	for j := e.idxOf[rec.ID] + 1; j < len(e.lines) && len(rec.Window) < windowTurns; j++ {
		o := e.lines[j]
		if role := roleOf(o); role == "user" || role == "assistant" {
			windowLine(rec, o, role)
		}
	}
}

// windowLine 收一条窗口对话：git commit / push、文字、MR 链接、sha。
func windowLine(rec *reviewacc.ExtractRecord, o obj, role string) {
	for _, x := range contentItems(o) {
		cmd := toolutil.JSString(get(x, "input")["command"])
		if str(x, "type") == "tool_use" && str(x, "name") == "Bash" && gitRe.MatchString(cmd) {
			rec.GitEvents = append(rec.GitEvents, reviewacc.GitEvent{Cmd: toolutil.Clip(cmd, 300), Ts: strPtr(o, "timestamp")})
		}
	}
	t := strings.TrimSpace(textOf(get(o, "message")["content"]))
	if t == "" {
		return
	}
	rec.Window = append(rec.Window, reviewacc.WindowTurn{Role: role, Text: toolutil.Clip(t, 600)})
	// MR / PR 链接：GitLab（…/-/merge_requests/N）与 GitHub（…/pull/N）两种形态，主机不限
	for _, u := range mrRe.FindAllString(t, -1) {
		if !contains(rec.MrUrls, u) {
			rec.MrUrls = append(rec.MrUrls, u)
		}
	}
	rec.Shas = addShas(rec.Shas, t)
}

// ExtractSession 从一份会话记录（已逐行解析）里取出全部 Agent 调用。subagentsDir 可空。
func ExtractSession(lines []map[string]any, subagentsDir string) []*reviewacc.ExtractRecord {
	e := &extractor{lines: lines, seen: map[string]*reviewacc.ExtractRecord{}, idxOf: map[string]int{}, byAgent: map[string]string{}}
	for i, o := range lines {
		e.onLine(o, i)
	}
	e.fromSubagents(subagentsDir)
	out := make([]*reviewacc.ExtractRecord, 0, len(e.order))
	for _, id := range e.order {
		e.fillWindow(e.seen[id])
		out = append(out, e.seen[id])
	}
	return out
}

// ReadJSONL 读 jsonl（坏行跳过）。
func ReadJSONL(path string) []map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, l := range strings.Split(string(b), "\n") {
		var o map[string]any
		if strings.TrimSpace(l) != "" && json.Unmarshal([]byte(l), &o) == nil && o != nil {
			out = append(out, o)
		}
	}
	return out
}

// Collect 扫 <dir>/<项目>/*.jsonl（mtime 在窗口内的），汇总全部 Agent 调用（按 id 去重、按 ts 过滤）。
func Collect(dir string, since time.Time) ([]*reviewacc.ExtractRecord, error) {
	projs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	c := &collector{since: since, seen: map[string]bool{}}
	for _, p := range projs {
		pd := filepath.Join(dir, p.Name())
		if st, err := os.Stat(pd); err == nil && st.IsDir() {
			c.project(pd)
		}
	}
	return c.out, nil
}

type collector struct {
	since time.Time
	seen  map[string]bool
	out   []*reviewacc.ExtractRecord
}

func (c *collector) project(pd string) {
	files, _ := os.ReadDir(pd)
	for _, f := range files {
		fp := filepath.Join(pd, f.Name())
		if st, err := os.Stat(fp); !strings.HasSuffix(f.Name(), ".jsonl") || err != nil || st.ModTime().Before(c.since) {
			continue
		}
		sub := filepath.Join(pd, strings.TrimSuffix(f.Name(), ".jsonl"), "subagents")
		for _, r := range ExtractSession(ReadJSONL(fp), sub) {
			if !c.seen[r.ID] && (r.Ts == nil || toolutil.ParseTime(*r.Ts) >= c.since.UnixMilli()) {
				c.seen[r.ID] = true
				c.out = append(c.out, r)
			}
		}
	}
}

// Extract 是命令行与周编排共用的入口：dir 为空 → 打印「未配置，跳过」并返回 false（不写 out）。
// out 为空时写 stdout。
func Extract(c *config.Config, dir string, days float64, out string, stdout, stderr io.Writer) (bool, error) {
	if dir == "" {
		toolutil.Skip(stderr, "会话记录目录（--dir 或 HARNESS_SESSION_LOG_DIR / sessionLogDir）")
		return false, nil
	}
	recs, err := Collect(dir, c.Now().Add(-time.Duration(days*float64(24*time.Hour))))
	if err != nil {
		return false, err
	}
	var b strings.Builder
	for _, r := range recs {
		b.Write(toolutil.Marshal(r, 0))
		b.WriteByte('\n')
	}
	if out == "" {
		_, err = io.WriteString(stdout, b.String())
		return true, err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return false, err
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o600); err != nil {
		return false, err
	}
	fmt.Fprintf(stderr, "review-extract：%d 条 → %s\n", len(recs), out)
	return true, nil
}

func run(e *registry.Env) int {
	days, err := strconv.ParseFloat(toolutil.Val(e.Args, "--days", "7"), 64)
	if err != nil {
		days = 7
	}
	dir := toolutil.Val(e.Args, "--dir", e.Config.SessionLogDir())
	if _, err := Extract(e.Config, dir, days, toolutil.Val(e.Args, "--out", ""), e.Stdout, e.Stderr); err != nil {
		fmt.Fprintf(e.Stderr, "🔴 review-extract：%v\n", err)
		return 2
	}
	return 0
}
