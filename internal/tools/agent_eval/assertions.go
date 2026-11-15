package agent_eval

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// MeasurementVersion 是断言语义的版本。新增断言类型、改任何一种的判定口径都必须加一：
// 基线存的是逐断言结论，尺子换了还按旧基线比，会把「换了尺子」当成「退化」，或把真退化掩盖掉。
const MeasurementVersion = 1

// ToolError 是工具自己坏了（参数错、用例坏、快照坏、基线不可比），退出码 2，绝不当通过。
type ToolError struct{ msg string }

func (e *ToolError) Error() string { return e.msg }

func toolErr(format string, a ...any) error { return &ToolError{fmt.Sprintf(format, a...)} }

// ToolCall 是快照里的一次工具调用。
type ToolCall struct {
	Name  string         `json:"name"`
	Args  map[string]any `json:"args"`
	OK    *bool          `json:"ok"`
	Error any            `json:"error"`
}

// Snapshot 是一条回答快照：采集侧产出的中立格式，引擎只读它。
type Snapshot struct {
	CaseID    string      `json:"case_id"`
	AgentID   string      `json:"agent_id"`
	Answer    *string     `json:"answer"`
	ToolCalls *[]ToolCall `json:"tool_calls"`
	file      string
}

// Assertion 是一条确定性断言。Note 记它编译自期望行为的哪一条要点。
type Assertion struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Params map[string]any `json:"params"`
	Note   string         `json:"note"`
}

// Verdict 是一条断言的结论。
type Verdict struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

type checkFn func(s Snapshot, p map[string]any) (bool, string)

// fallback 是兜底话术：只有道歉、推脱，没有实质内容。这是最低可用性判据，不是语义判断。
var fallback = []*regexp.Regexp{
	regexp.MustCompile(`^(抱歉|不好意思|对不起)[，,。.！!]?`),
	regexp.MustCompile(`无法回答|暂时(不能|无法)|请稍后再试`),
	regexp.MustCompile(`(?i)^sorry\b|cannot answer|try again later`),
}

var checks = map[string]checkFn{
	"must_contain_all":    mustContainAll,
	"must_contain_any":    mustContainAny,
	"must_not_contain":    mustNotContain,
	"answer_nonempty":     answerNonempty,
	"required_field":      requiredField,
	"field_value_in":      fieldValueIn,
	"required_tool_call":  requiredToolCall,
	"forbidden_tool_call": forbiddenToolCall,
	"max_tool_errors":     maxToolErrors,
}

// paramRules 与 checks 同源维护：每种断言的必填 / 可选参数及其形状。
// 空转断言（空关键词、缺字段名、缺工具名）永远不会失败，跑起来和「没有这条判据」一模一样，所以载入时就拦。
var paramRules = map[string]struct{ req, opt map[string]string }{
	"must_contain_all":    {req: map[string]string{"keywords": "strings"}},
	"must_contain_any":    {req: map[string]string{"keywords": "strings"}},
	"must_not_contain":    {req: map[string]string{"keywords": "strings"}},
	"answer_nonempty":     {opt: map[string]string{"min_chars": "count", "max_fallback_chars": "count"}},
	"required_field":      {req: map[string]string{"field": "string"}},
	"field_value_in":      {req: map[string]string{"field": "string", "values": "strings"}},
	"required_tool_call":  {req: map[string]string{"tool": "string"}, opt: map[string]string{"args": "object"}},
	"forbidden_tool_call": {req: map[string]string{"tool": "string"}},
	"max_tool_errors":     {opt: map[string]string{"max": "count"}},
}

func shapeOK(kind string, v any) bool {
	switch kind {
	case "string":
		s, ok := v.(string)
		return ok && strings.TrimSpace(s) != ""
	case "strings":
		return len(strs(v)) > 0 && len(strs(v)) == lenOf(v)
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "count":
		f, ok := v.(float64)
		return ok && f >= 0 && f == math.Trunc(f)
	}
	return false
}

func lenOf(v any) int {
	a, ok := v.([]any)
	if !ok {
		return -1
	}
	return len(a)
}

// strs 取出非空字符串元素；任何一个不是非空字符串，调用方用长度对比发现。
func strs(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// ValidateParams 在载入用例时检查一条断言的参数。未知类型同样是工具坏了，不是「跳过」。
func ValidateParams(a Assertion, where string) error {
	rules, ok := paramRules[a.Type]
	if !ok {
		return toolErr("%s：未知断言类型 %s", where, a.Type)
	}
	for k, kind := range rules.req {
		v, has := a.Params[k]
		if !has || !shapeOK(kind, v) {
			return toolErr("%s：断言 %s 的参数 %s 缺失或不合契约（要 %s）——空转断言永远不会失败，等于没有评测", where, a.Type, k, kind)
		}
	}
	for k, kind := range rules.opt {
		if v, has := a.Params[k]; has && !shapeOK(kind, v) {
			return toolErr("%s：断言 %s 的参数 %s 不合契约（要 %s）", where, a.Type, k, kind)
		}
	}
	return nil
}

// Evaluate 对一条快照判一条断言。
func Evaluate(a Assertion, s Snapshot) Verdict {
	pass, detail := checks[a.Type](s, a.Params)
	return Verdict{ID: a.ID, Type: a.Type, Pass: pass, Detail: detail}
}

func answer(s Snapshot) string {
	if s.Answer == nil {
		return ""
	}
	return *s.Answer
}

func calls(s Snapshot) []ToolCall {
	if s.ToolCalls == nil {
		return nil
	}
	return *s.ToolCalls
}

func mustContainAll(s Snapshot, p map[string]any) (bool, string) {
	var missing []string
	for _, k := range strs(p["keywords"]) {
		if !strings.Contains(answer(s), k) {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return false, "缺少关键词：" + strings.Join(missing, "、")
	}
	return true, "ok"
}

func mustContainAny(s Snapshot, p map[string]any) (bool, string) {
	for _, k := range strs(p["keywords"]) {
		if strings.Contains(answer(s), k) {
			return true, "命中关键词：" + k
		}
	}
	return false, "一个都没命中：" + strings.Join(strs(p["keywords"]), "、")
}

func mustNotContain(s Snapshot, p map[string]any) (bool, string) {
	var hits []string
	for _, k := range strs(p["keywords"]) {
		if strings.Contains(answer(s), k) {
			hits = append(hits, k)
		}
	}
	if len(hits) > 0 {
		return false, "出现禁答内容：" + strings.Join(hits, "、")
	}
	return true, "ok"
}

func count(p map[string]any, key string, def int) int {
	if f, ok := p[key].(float64); ok {
		return int(f)
	}
	return def
}

func answerNonempty(s Snapshot, p map[string]any) (bool, string) {
	text := strings.TrimSpace(answer(s))
	if len([]rune(text)) < max(count(p, "min_chars", 1), 1) {
		return false, "回答为空"
	}
	if len([]rune(text)) > count(p, "max_fallback_chars", 40) {
		return true, "ok"
	}
	for _, re := range fallback {
		if re.MatchString(text) {
			return false, "只有兜底话术，没有实质内容"
		}
	}
	return true, "ok"
}

var indexRe = regexp.MustCompile(`\[(\d+)\]`)

// lookup 按 a.b[0].c 取 JSON 里的值。
func lookup(v any, path string) any {
	for _, part := range strings.Split(indexRe.ReplaceAllString(path, ".$1"), ".") {
		if part == "" {
			continue
		}
		switch cur := v.(type) {
		case map[string]any:
			v = cur[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(cur) {
				return nil
			}
			v = cur[i]
		default:
			return nil
		}
	}
	return v
}

func jsonAnswer(s Snapshot) (any, string) {
	var v any
	if json.Unmarshal([]byte(answer(s)), &v) != nil {
		return nil, "回答不是合法 JSON（该断言要求结构化回答）"
	}
	return v, ""
}

func requiredField(s Snapshot, p map[string]any) (bool, string) {
	v, why := jsonAnswer(s)
	if why != "" {
		return false, why
	}
	field, _ := p["field"].(string)
	if val := lookup(v, field); val != nil && strings.TrimSpace(fmt.Sprint(val)) != "" {
		return true, "ok"
	}
	return false, "缺少字段或为空：" + field
}

func fieldValueIn(s Snapshot, p map[string]any) (bool, string) {
	v, why := jsonAnswer(s)
	if why != "" {
		return false, why
	}
	field, _ := p["field"].(string)
	got := fmt.Sprint(lookup(v, field))
	for _, ok := range strs(p["values"]) {
		if got == ok {
			return true, "ok"
		}
	}
	return false, fmt.Sprintf("字段 %s 取值 %q 不在允许集内", field, got)
}

// subset 判断 want 的每个键值都出现在 got 里（嵌套对象递归、数组按元素包含、标量按字符串相等）。
func subset(want, got map[string]any) bool {
	for k, w := range want {
		if !matches(w, got[k]) {
			return false
		}
	}
	return true
}

func matches(w, g any) bool {
	switch wv := w.(type) {
	case map[string]any:
		gv, ok := g.(map[string]any)
		return ok && subset(wv, gv)
	case []any:
		gv, ok := g.([]any)
		return ok && containsAll(gv, wv)
	default:
		return g != nil && fmt.Sprint(wv) == fmt.Sprint(g)
	}
}

func containsAll(have, want []any) bool {
	seen := map[string]bool{}
	for _, h := range have {
		seen[fmt.Sprint(h)] = true
	}
	for _, w := range want {
		if !seen[fmt.Sprint(w)] {
			return false
		}
	}
	return true
}

func requiredToolCall(s Snapshot, p map[string]any) (bool, string) {
	tool, _ := p["tool"].(string)
	want, _ := p["args"].(map[string]any)
	for _, c := range calls(s) {
		if c.Name == tool && (want == nil || subset(want, c.Args)) {
			return true, "ok"
		}
	}
	if want != nil {
		b, _ := json.Marshal(want)
		return false, fmt.Sprintf("未调用工具：%s（参数锚点 %s）", tool, b)
	}
	return false, "未调用工具：" + tool
}

func forbiddenToolCall(s Snapshot, p map[string]any) (bool, string) {
	tool, _ := p["tool"].(string)
	for _, c := range calls(s) {
		if c.Name == tool {
			return false, "调用了禁调工具：" + tool
		}
	}
	return true, "ok"
}

func maxToolErrors(s Snapshot, p map[string]any) (bool, string) {
	n := 0
	for _, c := range calls(s) {
		if (c.OK != nil && !*c.OK) || c.Error != nil {
			n++
		}
	}
	if limit := count(p, "max", 0); n > limit {
		return false, fmt.Sprintf("工具报错 %d 次（上限 %d）", n, limit)
	}
	return true, "ok"
}
