package review_extract

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
)

type Rec = reviewacc.ExtractRecord

func j(s string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		panic(err)
	}
	return m
}

func mk(v any) map[string]any { b, _ := json.Marshal(v); return j(string(b)) }

func A(id, desc string) map[string]any { return Ap(id, desc, "p", "/r/order-service", "feat/x") }

func Ap(id, desc, prompt, cwd, branch string) map[string]any {
	return mk(map[string]any{"type": "assistant", "timestamp": "2020-09-27T01:00:00Z", "cwd": cwd, "gitBranch": branch,
		"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "name": "Agent", "id": id,
			"input": map[string]any{"description": desc, "subagent_type": "general-purpose", "prompt": prompt}}}}})
}

func R(id string, content any, tur map[string]any) map[string]any {
	o := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": content}}}}
	if tur != nil {
		o["toolUseResult"] = tur
	}
	return mk(o)
}

func U(text string) map[string]any {
	return mk(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

func T(text string) map[string]any {
	return mk(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}}})
}

func B(cmd string) map[string]any {
	return mk(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "name": "Bash", "id": "b1", "input": map[string]any{"command": cmd}}}}})
}

func async(aid string) map[string]any {
	return map[string]any{"isAsync": true, "status": "async_launched", "agentId": aid}
}

func L(xs ...map[string]any) []map[string]any { return xs }

func src(r *Rec) string {
	if r.Report == nil {
		return r.ReportSource + ":<nil>"
	}
	return r.ReportSource + ":" + *r.Report
}

func windowHas(r *Rec, s string) bool {
	for _, w := range r.Window {
		if strings.Contains(w.Text, s) {
			return true
		}
	}
	return false
}

// 用例表。
func TestExtractSession(t *testing.T) {
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "agent-ag8.meta.json"), []byte(`{"toolUseId":"t8"}`), 0o600)
	t8, _ := json.Marshal(T("报告 D"))
	_ = os.WriteFile(filepath.Join(d, "agent-ag8.jsonl"), append(t8, '\n'), 0o600)
	d2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(d2, "agent-ag9.meta.json"), []byte(`{"toolUseId":"t9"}`), 0o600)
	t9, _ := json.Marshal(T("报告 E"))
	_ = os.WriteFile(filepath.Join(d2, "agent-ag9.jsonl"), append(t9, '\n'), 0o600)
	peer := mk(map[string]any{"type": "user", "origin": map[string]any{"kind": "peer", "from": "ag2", "body": "报告 B"},
		"message": map[string]any{"role": "user", "content": "Another Claude session sent a message"}})

	cases := []struct {
		name string
		got  []*Rec
		ok   func([]*Rec) bool
	}{
		// @positive-control: 同步调用有报告却提不出来 = 工具坏了
		{"同步报告", ExtractSession(L(A("t1", "Review x"), R("t1", "报告 A", nil), U("第 1 条不用改"), B("git commit -m x && git push origin HEAD")), ""),
			func(r []*Rec) bool {
				return all(len(r) == 1, src(r[0]) == "sync:报告 A", len(r[0].Window) >= 1, len(r[0].GitEvents) == 1)
			}},
		{"handback 报告", ExtractSession(L(A("t2", "Review y"), R("t2", "Async agent launched", async("ag2")), peer), ""),
			func(r []*Rec) bool { return src(r[0]) == "handback:报告 B" }},
		{"通知里的报告", ExtractSession(L(A("t3", "Review z"), R("t3", "x", async("ag3")),
			U("<task-notification><task-id>ag3</task-id><result>报告 C</result></task-notification>")), ""),
			func(r []*Rec) bool { return src(r[0]) == "notification:报告 C" }},
		{"无报告", ExtractSession(L(A("t4", "Review w"), R("t4", "x", async("ag4"))), ""),
			func(r []*Rec) bool { return src(r[0]) == "none:<nil>" }},
		{"同一 toolUseId 重复写入只算一次", ExtractSession(L(A("t5", "Review"), R("t5", "报告", nil), A("t5", "Review"), R("t5", "报告", nil)), ""),
			func(r []*Rec) bool { return len(r) == 1 }},
		{"window 里抓 MR 链接与 sha", ExtractSession(L(A("t6", "Review"), R("t6", "报告", nil), T("MR https://gitlab.example.com/team/x/-/merge_requests/12 sha deadbee1")), ""),
			func(r []*Rec) bool {
				return all(strings.HasSuffix(r[0].MrUrls[0], "/merge_requests/12"), contains(r[0].Shas, "deadbee1"))
			}},
		{"锚点取 cwd 与分支", ExtractSession(L(A("t7", "Review"), R("t7", "报告", nil)), ""),
			func(r []*Rec) bool {
				return all(*r[0].Anchors.Repo == "/r/order-service", *r[0].Anchors.Branch == "feat/x")
			}},
		{"window 里也认 GitHub PR 链接", ExtractSession(L(A("t6b", "Review"), R("t6b", "报告", nil), T("PR https://github.com/team/x/pull/7")), ""),
			func(r []*Rec) bool { return r[0].MrUrls[0] == "https://github.com/team/x/pull/7" }},
		{"prompt 里出现的 sha 排在 window 里出现的 sha 之前",
			ExtractSession(L(Ap("ta", "Review", "核对 commit a1a1a1a1 引入的改动", "/r/x", "main"), R("ta", "报告", nil), T("后续讨论又提到另一个 sha b2b2b2b2")), ""),
			func(r []*Rec) bool { return all(r[0].Shas[0] == "a1a1a1a1", contains(r[0].Shas, "b2b2b2b2")) }},
		{"纯数字 / 纯字母不算 sha", ExtractSession(L(A("tb", "Review"), R("tb", "报告", nil), T("1234567 abcdefa deadbee1")), ""),
			func(r []*Rec) bool { return all(len(r[0].Shas) == 1, r[0].Shas[0] == "deadbee1") }},
		{"subagents 目录兜底", ExtractSession(L(A("t8", "Review"), R("t8", "Async agent launched STUB", async("ag8")), U("这是窗口里的文本")), d),
			func(r []*Rec) bool {
				return all(src(r[0]) == "subagents:报告 D", windowHas(r[0], "这是窗口"), !windowHas(r[0], "STUB"))
			}},
		{"meta.json 读取（无 async 启动）", ExtractSession(L(A("t9", "Review")), d2),
			func(r []*Rec) bool {
				return all(len(r) == 1, src(r[0]) == "subagents:报告 E", !windowHas(r[0], "Async agent launched"))
			}},
		{"window 最多 30 条", ExtractSession(append(L(A("tw", "Review"), R("tw", "报告", nil)), repeat(T("x"), 40)...), ""),
			func(r []*Rec) bool { return len(r[0].Window) == 30 }},
	}
	for _, tc := range cases {
		if len(tc.got) == 0 || !tc.ok(tc.got) {
			b, _ := json.Marshal(tc.got)
			t.Errorf("FAIL %s: %s", tc.name, b)
		}
	}
}

func repeat(x map[string]any, n int) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = x
	}
	return out
}

// 端到端：<dir>/<项目>/*.jsonl → --out 文件；键序固定；未配置目录 → 跳过。
func TestRun(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "p1")
	_ = os.MkdirAll(proj, 0o700)
	var b strings.Builder
	for _, l := range L(A("t1", "Review x"), R("t1", "报告 A", nil)) {
		x, _ := json.Marshal(l)
		b.Write(append(x, '\n'))
	}
	b.WriteString("not json\n")
	_ = os.WriteFile(filepath.Join(proj, "s.jsonl"), []byte(b.String()), 0o600)
	now := time.Date(2020, 9, 28, 0, 0, 0, 0, time.UTC)
	_ = os.Chtimes(filepath.Join(proj, "s.jsonl"), now, now)
	call := func(env map[string]string, at time.Time, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir(), Now: func() time.Time { return at }})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	out := filepath.Join(t.TempDir(), "sub", "x.jsonl")
	c1, _, e1 := call(map[string]string{"HARNESS_SESSION_LOG_DIR": root}, now, "--out", out)
	got, _ := os.ReadFile(out)
	c2, o2, _ := call(map[string]string{}, now, "--dir", root)
	c3, o3, _ := call(map[string]string{}, now.Add(30*24*time.Hour), "--dir", root)
	c4, _, e4 := call(map[string]string{}, now)
	cases := []struct {
		name string
		ok   bool
	}{
		{"写 --out 并报条数", all(c1 == 0, strings.Contains(e1, "1 条"), strings.HasPrefix(string(got), `{"id":"t1","session":null,"ts":"2020-09-27T01:00:00Z","cwd":"/r/order-service","gitBranch":"feat/x","description":"Review x","subagent_type":"general-purpose","prompt":"p","report":"报告 A","reportSource":"sync","window":[],"gitEvents":[],"mrUrls":[],"shas":[],"anchors":{"repo":"/r/order-service","branch":"feat/x"}}`))},
		{"--dir 写 stdout", all(c2 == 0, strings.Count(o2, "\n") == 1)},
		{"窗口外的会话不收", all(c3 == 0, o3 == "")},
		{"没配目录 → 跳过 exit 0", all(c4 == 0, strings.Contains(e4, "⏭ 未配置 会话记录目录"))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s", tc.name, got)
		}
	}
}
