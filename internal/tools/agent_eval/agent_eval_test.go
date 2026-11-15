package agent_eval

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func snap(answer string, calls ...ToolCall) Snapshot {
	if calls == nil {
		calls = []ToolCall{}
	}
	return Snapshot{CaseID: "c1", Answer: &answer, ToolCalls: &calls}
}

func params(js string) map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(js), &m)
	return m
}

func ok(b bool) *bool { return &b }

func TestAssertions(t *testing.T) {
	s := snap(`{"coupon_id":"c1","state":"used","lines":[{"sku":"a"}]}`,
		ToolCall{Name: "db-query", Args: map[string]any{"table": "user_coupon", "filter": map[string]any{"order": "o1"}}, OK: ok(true)})
	text := snap("未达门槛：赠品不计入门槛")
	cases := []struct {
		name string
		s    Snapshot
		typ  string
		p    string
		want bool
	}{
		// @positive-control: 每种断言各有一条必过、一条必败；引擎或判据坏了，这些必然有一条结论翻转。
		{"全部关键词命中", text, "must_contain_all", `{"keywords":["未达门槛","赠品"]}`, true},
		{"缺一个关键词必须失败", text, "must_contain_all", `{"keywords":["未达门槛","过期"]}`, false},
		{"任一命中", text, "must_contain_any", `{"keywords":["过期","赠品"]}`, true},
		{"一个都没命中必须失败", text, "must_contain_any", `{"keywords":["过期"]}`, false},
		{"出现禁答内容必须失败", text, "must_not_contain", `{"keywords":["赠品"]}`, false},
		{"没出现禁答内容", text, "must_not_contain", `{"keywords":["系统故障"]}`, true},
		{"空回答必须失败", snap("   "), "answer_nonempty", `{}`, false},
		{"只有兜底话术必须失败", snap("抱歉，暂时无法回答"), "answer_nonempty", `{}`, false},
		{"有实质内容", text, "answer_nonempty", `{}`, true},
		{"字段取到值", s, "required_field", `{"field":"lines[0].sku"}`, true},
		{"非 JSON 回答取字段必须失败", text, "required_field", `{"field":"state"}`, false},
		{"字段取值在允许集", s, "field_value_in", `{"field":"state","values":["used","locked"]}`, true},
		{"字段取值越界必须失败", s, "field_value_in", `{"field":"state","values":["available"]}`, false},
		{"工具与参数锚点命中", s, "required_tool_call", `{"tool":"db-query","args":{"filter":{"order":"o1"}}}`, true},
		{"参数锚点不符必须失败", s, "required_tool_call", `{"tool":"db-query","args":{"table":"orders"}}`, false},
		{"调了禁调工具必须失败", s, "forbidden_tool_call", `{"tool":"db-query"}`, false},
		{"工具报错超上限必须失败", snap("x", ToolCall{Name: "a", OK: ok(false)}), "max_tool_errors", `{"max":0}`, false},
		{"工具全成功", s, "max_tool_errors", `{}`, true},
	}
	for _, c := range cases {
		a := Assertion{ID: "a", Type: c.typ, Params: params(c.p)}
		if err := ValidateParams(a, "t"); err != nil {
			t.Fatalf("%s：参数本应合法：%v", c.name, err)
		}
		if v := Evaluate(a, c.s); v.Pass != c.want {
			t.Errorf("%s：pass=%v detail=%s", c.name, v.Pass, v.Detail)
		}
	}
}

func TestIdleAssertionsAreRejected(t *testing.T) {
	bad := []Assertion{
		{Type: "must_contain_all", Params: params(`{"keywords":[]}`)},
		{Type: "must_contain_all", Params: params(`{"keywords":"赠品"}`)},
		{Type: "must_contain_any", Params: params(`{"keywords":["", "x"]}`)},
		{Type: "required_field", Params: params(`{}`)},
		{Type: "max_tool_errors", Params: params(`{"max":-1}`)},
		{Type: "no_such_type", Params: params(`{}`)},
	}
	for _, a := range bad {
		if err := ValidateParams(a, "t"); err == nil {
			t.Errorf("空转或漂移的断言必须被拦：%+v", a)
		}
	}
}

func TestCompare(t *testing.T) {
	suite := Suite{ID: "eval/cases/kb", AgentID: "bot"}
	failed := []CaseResult{{ID: "c1", Status: "failed", Assertions: []Verdict{{ID: "a", Pass: false}}}}
	passed := []CaseResult{{ID: "c1", Status: "passed", Assertions: []Verdict{{ID: "a", Pass: true}}}}
	baseCases := map[string]BaselineCase{"c1": {Status: "passed", Assertions: map[string]bool{"a": true}}}
	good := &Baseline{Suite: "./eval/cases/kb", AgentID: "bot", MeasurementVersion: MeasurementVersion, Cases: baseCases}
	cases := []struct {
		name string
		rs   []CaseResult
		b    *Baseline
		kind string
		reg  *bool
	}{
		{"没有基线 = 不可比", failed, nil, "no_baseline", nil},
		{"空基线 = 不可比（没判过不等于没退化）", failed, &Baseline{Suite: suite.ID, AgentID: "bot", MeasurementVersion: MeasurementVersion, Cases: map[string]BaselineCase{}}, "empty_baseline", nil},
		{"尺子版本变了 = 不可比", failed, &Baseline{Suite: suite.ID, AgentID: "bot", MeasurementVersion: MeasurementVersion + 1, Cases: baseCases}, "measurement_changed", nil},
		{"外来基线：suite 不同 = 不可比", passed, &Baseline{Suite: "eval/cases/other", AgentID: "bot", MeasurementVersion: MeasurementVersion, Cases: baseCases}, KindForeignBaseline, nil},
		{"外来基线：agent_id 不同 = 不可比", passed, &Baseline{Suite: suite.ID, AgentID: "other", MeasurementVersion: MeasurementVersion, Cases: baseCases}, KindForeignBaseline, nil},
		{"题号零重叠 = 不可比", []CaseResult{{ID: "new", Status: "passed"}}, good, KindNoOverlap, nil},
		{"正常回归：通过 → 失败 = 退化", failed, good, "regression_check", ok(true)},
		{"正常未回归：通过 → 通过", passed, good, "regression_check", ok(false)},
	}
	for _, c := range cases {
		got := Compare(suite, c.rs, c.b)
		if got.Kind != c.kind || (got.Regressed == nil) != (c.reg == nil) || (c.reg != nil && *got.Regressed != *c.reg) {
			t.Errorf("%s：%+v", c.name, got)
		}
		if got.Regressed == nil && got.Reason == "" {
			t.Errorf("%s：不可比必须给出原因", c.name)
		}
	}
	mixed := append([]CaseResult{{ID: "new", Status: "failed"}}, passed...)
	if got := Compare(suite, mixed, good); got.Regressed == nil || *got.Regressed {
		t.Errorf("基线里没有的新题不算退化：%+v", got)
	}
}

func TestWrongBaselineIsExit2InAnyMode(t *testing.T) {
	foreign := Comparison{Kind: KindForeignBaseline}
	none := Comparison{Kind: KindNoOverlap}
	for _, mode := range []string{"never", "failure", "regression"} {
		if failCode(mode, Aggregate{}, foreign) != 2 || failCode(mode, Aggregate{}, none) != 2 {
			t.Errorf("--fail-on %s：外来基线 / 零重叠必须退出 2", mode)
		}
	}
}

type fx struct{ dir string }

func newFx(t *testing.T) fx {
	f := fx{t.TempDir()}
	f.write(t, "cases/c1.json", `{"id":"c1","agent_id":"bot","question":"q","expected_behavior":"e","assertions":[{"id":"a","type":"must_contain_all","params":{"keywords":["门槛"]}}]}`)
	f.write(t, "runs/c1.json", `{"case_id":"c1","agent_id":"bot","answer":"未达门槛","tool_calls":[]}`)
	return f
}

func (f fx) write(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(f.dir, rel)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, []byte(body), 0o644) != nil {
		t.Fatal("写夹具失败")
	}
}

func (f fx) p(rel string) string { return filepath.Join(f.dir, rel) }

func runIn(args ...string) (int, string) {
	var out, errb bytes.Buffer
	rc := run(&registry.Env{Ctx: context.Background(), Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

func TestRunEndToEnd(t *testing.T) {
	f := newFx(t)
	base := []string{"--suite", f.p("cases"), "--input", f.p("runs")}
	if rc, out := runIn(append(base, "--baseline-out", f.p("base.json"))...); rc != 0 || !strings.Contains(out, "通过 1") {
		t.Fatalf("写基线：rc=%d %s", rc, out)
	}
	if rc, out := runIn(append(base, "--baseline", f.p("base.json"), "--fail-on", "regression")...); rc != 0 {
		t.Fatalf("与自己的基线比不退化：rc=%d %s", rc, out)
	}
	f.write(t, "runs/c1.json", `{"case_id":"c1","agent_id":"bot","answer":"不知道","tool_calls":[]}`)
	if rc, out := runIn(append(base, "--baseline", f.p("base.json"), "--fail-on", "regression")...); rc != 1 || !strings.Contains(out, `"regressed": true`) {
		t.Fatalf("回答变差必须判退化：rc=%d %s", rc, out)
	}
	if rc, _ := runIn(append(base, "--fail-on", "regression")...); rc != 2 {
		t.Fatal("regression 模式没有基线必须退出 2")
	}
	if rc, _ := runIn(append(base, "--fail-on", "failure")...); rc != 1 {
		t.Fatal("failure 模式下有失败题必须退出 1")
	}
}

func TestWrongBaselineEndToEnd(t *testing.T) {
	f := newFx(t)
	base := []string{"--suite", f.p("cases"), "--input", f.p("runs")}
	f.write(t, "foreign.json", `{"schema_version":"1","suite":"x/other","agent_id":"bot","measurement_version":1,"cases":{"c1":{"status":"passed","assertions":{"a":true}}}}`)
	if rc, out := runIn(append(base, "--baseline", f.p("foreign.json"), "--fail-on", "regression")...); rc != 2 || strings.Contains(out, `"regressed": false`) || !strings.Contains(out, KindForeignBaseline) {
		t.Fatalf("外来基线必须退出 2 且不报 regressed:false：rc=%d %s", rc, out)
	}
	f.write(t, "disjoint.json", `{"schema_version":"1","suite":"cases","agent_id":"bot","measurement_version":1,"cases":{"zz":{"status":"passed","assertions":{"a":true}}}}`)
	if rc, out := runIn(append(base, "--baseline", f.p("disjoint.json"))...); rc != 2 || strings.Contains(out, `"regressed": false`) || !strings.Contains(out, KindNoOverlap) {
		t.Fatalf("零重叠必须退出 2 且不报 regressed:false：rc=%d %s", rc, out)
	}
}

func TestToolBrokenIsExit2(t *testing.T) {
	f := newFx(t)
	f.write(t, "empty/.keep", "")
	f.write(t, "badrun/c1.json", `{"case_id":"c1","tool_calls":[]}`)
	f.write(t, "nocalls/c1.json", `{"case_id":"c1","answer":"x"}`)
	f.write(t, "noassert/c1.json", `{"id":"c1","agent_id":"bot","question":"q","expected_behavior":"e","assertions":[]}`)
	cases := []struct {
		name string
		args []string
	}{
		{"空套件", []string{"--suite", f.p("empty"), "--input", f.p("runs")}},
		{"快照缺 answer", []string{"--suite", f.p("cases"), "--input", f.p("badrun")}},
		{"快照缺 tool_calls", []string{"--suite", f.p("cases"), "--input", f.p("nocalls")}},
		{"题目没有断言", []string{"--suite", f.p("noassert"), "--input", f.p("runs")}},
		{"缺必填参数", []string{"--suite", f.p("cases")}},
		{"未知 fail-on", []string{"--suite", f.p("cases"), "--input", f.p("runs"), "--fail-on", "maybe"}},
	}
	for _, c := range cases {
		if rc, out := runIn(c.args...); rc != 2 {
			t.Errorf("%s：必须退出 2（工具坏了，不是通过），rc=%d %s", c.name, rc, out)
		}
	}
}
