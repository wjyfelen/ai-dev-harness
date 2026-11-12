package hook_feedback

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// 用例表（误报必须带理由 + 聚合计数）。
func TestJudgement(t *testing.T) {
	agg := Aggregate([]Record{{Hook: "a", Verdict: "false-positive"}, {Hook: "a", Verdict: "correct"}, {Hook: "b", Verdict: "false-positive"}})
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 「误报无理由 → 不合法」必然命中——它判成合法就只可能是本工具坏了
		{"误报无理由时应判为不合法", NeedWhy("false-positive", "")},
		{"误报带理由时不该判为不合法", !NeedWhy("false-positive", "x")},
		{"拦对了不需要理由", !NeedWhy("correct", "")},
		{"聚合计数", all(len(agg) == 2, agg[0] == Agg{"a", 1, 1}, agg[1] == Agg{"b", 1, 0})},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s", tc.name)
		}
	}
}

func env(t *testing.T, state string, now time.Time) func(args ...string) (int, string, string) {
	vars := map[string]string{}
	if state != "" {
		vars["HARNESS_STATE_DIR"] = state
	}
	c := config.Load(config.Options{Env: vars, Home: t.TempDir(), Now: func() time.Time { return now }})
	return func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
}

// 端到端：真写临时 stateDir，再 --list 读回。
func TestEndToEnd(t *testing.T) {
	st := t.TempDir()
	now := time.Date(2020, 9, 28, 2, 0, 0, 0, time.UTC)
	h := env(t, st, now)
	c1, o1, _ := h("--hook", "go-lint-guard", "--false-positive", "--why", "测试文件")
	c2, _, e2 := h("--hook", "go-lint-guard", "--false-positive")
	c3, _, _ := h("--hook", "x")
	c4, _, _ := h("--correct")
	c5, _, _ := h("--hook", "pii-log-guard", "--correct")
	cl, ol, _ := h("--list")
	cj, oj, _ := h("--list", "--json")
	later := env(t, st, now.Add(40*24*time.Hour))
	_, oOld, _ := later("--list")
	none := env(t, "", now)
	cs, _, es := none("--hook", "x", "--correct")
	b, _ := os.ReadFile(filepath.Join(st, "hook-feedback", "feedback.jsonl"))
	cases := []struct {
		name string
		ok   bool
	}{
		{"误报带理由写入并回读", all(c1 == 0, strings.Contains(o1, "✅ 已记：go-lint-guard false-positive —— 测试文件"))},
		{"误报无理由 → 2", all(c2 == 2, strings.Contains(e2, "误报必须写 --why"))},
		{"没给判定 → 2", c3 == 2},
		{"没给 --hook → 2", c4 == 2},
		{"拦对 → 0，why 不落盘", all(c5 == 0, strings.Count(string(b), "\n") == 2, !strings.Contains(strings.Split(string(b), "\n")[1], "why"))},
		{"列表聚合", all(cl == 0, strings.Contains(ol, "近 30 天回执 2 条"), strings.Contains(ol, "误报 1 · 拦对 0"), strings.Contains(ol, "2020-09-28T02:00 go-lint-guard false-positive —— 测试文件"))},
		{"--json", all(cj == 0, strings.Contains(oj, `"hook": "pii-log-guard"`))},
		{"窗口外 → 没有回执", strings.Contains(oOld, "近 30 天没有回执记录")},
		{"没配 stateDir → 跳过 exit 0", all(cs == 0, strings.Contains(es, "⏭ 未配置 stateDir"))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s", tc.name, ol)
		}
	}
}
