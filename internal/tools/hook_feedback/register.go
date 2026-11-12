// Package hook_feedback：给钩子的判定打回执：这次拦对了吗。
//
// 治的问题：度量里「① 拦住了吗」缺的最后一格是**误报率**。触发数、真拦下数都能从会话记录里回溯，
// 唯独「这次拦得对不对」**只有人知道**。
//
// 🔴 这条**没法完全机械化**，别假装能：自动判「误报」的唯一可用信号是「拦完之后原样重跑」，
// 而有的守卫的设计**就是**允许原样重跑放行——同一个信号两种含义。所以这里只把人的判断留下来，
// 并且让分母永远诚实：误报率 = 已标注的误报数 ÷ 窗口内钩子触发数，分子只算标注过的 —— 是**下限**。
//
// 状态目录与钩子同一套配置：HARNESS_STATE_DIR / stateDir；没配 → 打印「未配置，跳过」exit 0。
// 退出码：0 正常 / 2 = 参数错、写入失败。
package hook_feedback

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "hook-feedback"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "给钩子判定打回执（拦对 / 误报），补上误报率这一格", Status: registry.Implemented,
		Describe: map[string]any{
			"tool":    Name,
			"purpose": "给钩子判定打回执（拦对/误报），补上度量里唯一只有人知道的那一格：误报率。",
			"usage":   "harness tool hook-feedback --hook <名> (--false-positive --why <理由> | --correct) | --list [--days N]",
			"request": map[string]any{
				"required": []string{"--hook <钩子名>（与 --list 二选一）"},
				"optional": []string{"--false-positive 与 --why <理由>（误报必须写理由）", "--correct（拦对了）", "--list", "--days（默认 30）", "--json"},
			},
			"response":              map[string]any{"fields": []string{"写入确认，或按钩子聚合的回执清单"}},
			"read_only":             false,
			"confirmation_required": false,
			"side_effects":          "追加一行到 <stateDir>/hook-feedback/feedback.jsonl（只追加，不改历史）；stateDir 未配置时跳过",
		},
		Run: run,
	})
}

// Record 是一条回执。
type Record struct {
	Ts      string `json:"ts"`
	Hook    string `json:"hook"`
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
}

// NeedWhy 判「误报却没写理由」——没理由的记录回头没人知道当时为什么判成误报，等于没记。
func NeedWhy(verdict, why string) bool { return verdict == "false-positive" && why == "" }

// Agg 是某个钩子的回执计数。
type Agg struct {
	Hook   string
	FP, OK int
}

// Aggregate 按钩子聚合（顺序 = 首次出现顺序）。
func Aggregate(rows []Record) []Agg {
	idx := map[string]int{}
	var out []Agg
	for _, r := range rows {
		i, ok := idx[r.Hook]
		if !ok {
			i = len(out)
			idx[r.Hook] = i
			out = append(out, Agg{Hook: r.Hook})
		}
		if r.Verdict == "false-positive" {
			out[i].FP++
		} else {
			out[i].OK++
		}
	}
	return out
}

// ReadAll 读全部回执（坏行跳过；文件不在 → 空）。
func ReadAll(path string) []Record {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 16<<20)
	var out []Record
	for sc.Scan() {
		var r Record
		if l := sc.Text(); l != "" && json.Unmarshal([]byte(l), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

func run(e *registry.Env) int {
	c := e.Config
	base := c.StateBase()
	if base == "" {
		toolutil.Skip(e.Stderr, "stateDir（HARNESS_STATE_DIR）")
		return 0
	}
	log := filepath.Join(base, "hook-feedback", "feedback.jsonl")
	if toolutil.Has(e.Args, "--list") {
		return list(e, log)
	}
	return record(e, log)
}

func list(e *registry.Env, log string) int {
	days, _ := strconv.ParseFloat(toolutil.Val(e.Args, "--days", "30"), 64)
	if days == 0 {
		days = 30
	}
	since := e.Config.Now().UnixMilli() - int64(days*86400000)
	var rows []Record
	for _, r := range ReadAll(log) {
		if toolutil.ParseTime(r.Ts) >= since {
			rows = append(rows, r)
		}
	}
	if toolutil.Has(e.Args, "--json") {
		if rows == nil {
			rows = []Record{}
		}
		toolutil.PrintJSON(e.Stdout, rows)
		return 0
	}
	d := toolutil.FormatNum(days)
	if len(rows) == 0 {
		fmt.Fprintf(e.Stdout, "近 %s 天没有回执记录。误报了就记一笔——不记，误报率就永远是 0，而 0 是假的。\n", d)
		return 0
	}
	fmt.Fprintf(e.Stdout, "近 %s 天回执 %d 条：\n", d, len(rows))
	for _, a := range Aggregate(rows) {
		fmt.Fprintf(e.Stdout, "  %-30s 误报 %d · 拦对 %d\n", a.Hook, a.FP, a.OK)
	}
	fmt.Fprintln(e.Stdout, "\n明细：")
	for _, r := range rows {
		why := ""
		if r.Why != "" {
			why = " —— " + r.Why
		}
		fmt.Fprintf(e.Stdout, "  %s %s %s%s\n", toolutil.Clip(r.Ts, 16), r.Hook, r.Verdict, why)
	}
	return 0
}

func verdictOf(args []string) string {
	switch {
	case toolutil.Has(args, "--false-positive"):
		return "false-positive"
	case toolutil.Has(args, "--correct"):
		return "correct"
	}
	return ""
}

func record(e *registry.Env, log string) int {
	hook := toolutil.Val(e.Args, "--hook", "")
	if hook == "" {
		fmt.Fprintln(e.Stderr, "缺 --hook。用法见 --describe")
		return 2
	}
	verdict := verdictOf(e.Args)
	if verdict == "" {
		fmt.Fprintln(e.Stderr, "要么 --false-positive（须带 --why），要么 --correct")
		return 2
	}
	why := toolutil.Val(e.Args, "--why", "")
	if NeedWhy(verdict, why) {
		fmt.Fprintln(e.Stderr, "🔴 误报必须写 --why：没理由的记录回头没人知道当时为什么判成误报，等于没记")
		return 2
	}
	rec := Record{Ts: toolutil.ISOTime(e.Config.Now()), Hook: hook, Verdict: verdict, Why: why}
	if err := appendLine(log, rec); err != nil {
		fmt.Fprintf(e.Stderr, "写入失败：%v\n", err)
		return 2
	}
	// 回读确认（跑了 ≠ 写进去了）
	all := ReadAll(log)
	if len(all) == 0 || all[len(all)-1].Ts != rec.Ts {
		fmt.Fprintln(e.Stderr, "🔴 写入后回读不到，检查 "+log)
		return 2
	}
	tail := ""
	if why != "" {
		tail = " —— " + why
	}
	fmt.Fprintf(e.Stdout, "✅ 已记：%s %s%s\n", hook, verdict, tail)
	return 0
}

func appendLine(path string, rec Record) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(strings.TrimSpace(string(toolutil.Marshal(rec, 0))) + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
