package reviewacc

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

func draft(o DraftOpts) string {
	if o.Doc == "" {
		o.Doc = DOC
	}
	if o.LabelsFile == "" {
		o.LabelsFile, o.StatsFile = "l", "s"
	}
	if o.Branch == "" {
		o.Branch = "b"
	}
	return DraftPrompt(o)
}

func label() string { return LabelPrompt(LabelOpts{ExtractFile: "e", OutFile: "o", Doc: DOC}) }

func day(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// 用例表，并补边界。
func TestLib(t *testing.T) {
	seq := []float64{0.9, 0.1, 0.5}
	k := 0
	fixed := func() float64 { v := seq[k]; k++; return v }
	shuffled := Shuffle([]int{1, 2, 3, 4}, fixed)
	src := []int{1, 2, 3, 4, 5}
	perm := Shuffle(src, func() float64 { return 0.3 })
	sorted := append([]int(nil), perm...)
	sort.Ints(sorted)
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 真 token 形态脱不掉 = 会把凭证推进 MR 描述
		{"脱敏 PRIVATE-TOKEN", !strings.Contains(Redact(`curl -H "PRIVATE-TOKEN: glpat-abcDEF1234567890xyz"`), "abcDEF")},
		// 🔴 假 webhook 用拼接写：整串字面量会被 CI 的 secret-scan 当真凭证拦下
		{"脱敏 webhook", !strings.Contains(Redact("https://im.example.com/api/"+"hook/"+"0f3c2a1b-1111-2222-3333-444455556666"), "0f3c2a1b")},
		{"脱敏 Bearer", !strings.Contains(Redact("Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.x.y"), "eyJhbGci")},
		{"脱敏 cookie 整行", Redact("Cookie: a=1; b=2\nnext") == "Cookie: <REDACTED>\nnext"},
		{"脱敏 sk-", !strings.Contains(Redact("key sk-abcdefghijklmnop1234"), "abcdefgh")},
		{"脱敏 slack", !strings.Contains(Redact("https://hooks.slack.com/services/T0/B0/xyz"), "T0/B0")},
		{"quote 截 80 字", len([]rune(Quote(strings.Repeat("字", 200)))) <= 81},
		{"quote 压空白", Quote("  a \n\t b  ") == "a b"},
		{"parseModelJson 取 json 代码块", marshal(ParseModelJSON("说明\n```json\n{\"a\":1}\n```\n尾巴")) == `{"a":1}`},
		{"parseModelJson 多块取最后一个", marshal(ParseModelJSON("```json\n{\"a\":1}\n```\n```json\n{\"a\":2}\n```")) == `{"a":2}`},
		{"parseModelJson 取裸对象", marshal(ParseModelJSON(`前 {"b":[1,2]} 后`)) == `{"b":[1,2]}`},
		{"parseModelJson 截断 → null", ParseModelJSON("```json\n{\"a\":1,") == nil},
		{"parseModelJson 无 JSON → null", ParseModelJSON("一些解释但没有 JSON") == nil},
		{"isoWeek", IsoWeek(day("2020-09-28T03:00:00Z")) == "2020-W40"},
		{"isoWeek 跨年 2020-12-31", IsoWeek(day("2020-12-31T12:00:00Z")) == "2020-W53"},
		{"isoWeek 跨年 2021-01-01", IsoWeek(day("2021-01-01T12:00:00Z")) == "2020-W53"},
		{"nextRmNumber 跨文件取最大+1", NextRmNumber([]string{"## RM-001 a\n## RM-003 b", "## RM-002 c"}) == 4},
		{"nextRmNumber 无条目 → 1", NextRmNumber([]string{"# 空"}) == 1},
		{"labelPrompt 指向判据文档与节", all(strings.Contains(label(), "review-accuracy.md"), strings.Contains(label(), "## 三、判定"))},
		{"draftPrompt 带 RM 起始编号与禁合并", all(strings.Contains(draft(DraftOpts{RmStart: 7}), "RM-007"), strings.Contains(draft(DraftOpts{RmStart: 7}), "禁止合并"))},
		{"reviewPrompt 只读", strings.Contains(ReviewPrompt(ReviewOpts{Branch: "b", LabelsFile: "l", ExtractFile: "e", Doc: DOC}), "只读")},
		{"reviewPrompt 带上原始对话文件路径", strings.Contains(ReviewPrompt(ReviewOpts{Branch: "b", LabelsFile: "l", ExtractFile: "extract-2020-W40.jsonl", Doc: DOC}), "extract-2020-W40.jsonl")},
		{"labelPrompt 约束 reviewId 必须等于 extract 的 id", strings.Contains(label(), "reviewId 必须等于")},
		{"labelPrompt 约束 errorType 只写 E1~E7 两个字符", strings.Contains(label(), "E1~E7")},
		{"labelPrompt 约束 section 不带「## 」前缀", regexp.MustCompile(`不带.*##`).MatchString(label())},
		{"labelPrompt 约束 verdict 六选一", strings.Contains(label(), "采纳、否掉、范围外另开、存疑未决、没人处理、无法判定")},
		{"shuffle：固定 rand 序列复现 Fisher-Yates 轨迹", marshal(shuffled) == "[3,2,1,4]"},
		{"shuffle：结果是原数组的一个排列（不丢不重不改值）", all(marshal(sorted) == "[1,2,3,4,5]", marshal(src) == "[1,2,3,4,5]")},
		{"draftPrompt 不带写死的仓与凭证位置", all(!strings.Contains(draft(DraftOpts{RepoDir: "/r", Project: "team/rules"}), "~/"), strings.Contains(draft(DraftOpts{RepoDir: "/r", Project: "team/rules"}), "team/rules"))},
		{"draftPrompt 规定 MR 标题前缀", strings.Contains(draft(DraftOpts{Branch: "auto/review-accuracy-2020-W40"}), "review-accuracy 2020-W40:")},
		{"draftPrompt 周号取自分支名不再写死", all(strings.Contains(draft(DraftOpts{Branch: "auto/review-accuracy-2021-W02"}), "review-accuracy 2021-W02:"), !strings.Contains(draft(DraftOpts{Branch: "auto/review-accuracy-2021-W02"}), "2020-W40"))},
		{"draftPrompt 空列表写成 [] 与 {}", all(strings.Contains(draft(DraftOpts{}), "未合的本工具 MR：[]"), strings.Contains(draft(DraftOpts{}), "计数 {}"))},
		{"draftPrompt 配了远端写进 push 目标", all(strings.Contains(draft(DraftOpts{Remote: "up", BaseBranch: "dev"}), "从 up/dev 建分支"), strings.Contains(draft(DraftOpts{Remote: "up"}), "push 到 up"))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s", tc.name)
		}
	}
}

func marshal(v any) string { b, _ := json.Marshal(v); return string(b) }

func L(verdict string, kv ...any) map[string]any {
	m := map[string]any{"reviewId": "r1", "gate": "②", "item": 0.0, "verdict": verdict, "decidedBy": "user", "errorType": nil, "diffStatus": nil}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func near(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 1e-9 }

// 用例表。
func TestComputeStats(t *testing.T) {
	items := []map[string]any{
		L("采纳", "diffStatus", "changed"), L("采纳", "diffStatus", "unchanged"), L("范围外另开"),
		L("否掉", "errorType", "E1", "diffStatus", "unchanged"), L("否掉", "errorType", "E5", "decidedBy", "agent", "gate", "①.6"),
		L("存疑未决"), L("无法判定"), L("没人处理"),
		{"reviewId": "r1", "item": -1.0, "okCount": 4.0},
		{"reviewId": "r1", "item": -1.0, "ok_count": 2.0},
	}
	half := 0.5
	s := ComputeStats(items, &PrevStats{Accuracy: &half})
	gate, _ := s.ByGate.Get("②")
	agent, _ := s.ByDecider.Get("agent")
	okc, _ := s.Counts.Get("已核无问题")
	e1, _ := s.ByErrorType.Get("E1")
	e5, _ := s.ByErrorType.Get("E5")
	empty := ComputeStats(nil, nil)
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 固定夹具的准确率算不对 = 公式坏了
		{"准确率 3/5", near(s.Accuracy, 0.6)},
		{"没人处理比例 = 1/8", near(s.UnhandledRate, 1.0/8)},
		{"已核无问题单独计数（okCount + ok_count 两种拼法都算）", okc == 6.0},
		{"按关：②  3/4", all(near(gate.(Acc).Accuracy, 0.75), gate.(Acc).N == 4)},
		{"按判定人：agent 0/1", all(near(agent.(Acc).Accuracy, 0), agent.(Acc).N == 1)},
		{"错误类型计数", all(e1 == 1, e5 == 1)},
		{"一致性：采纳+changed、否掉+unchanged 为一致，采纳+unchanged 为冲突", all(s.Consistency.Agree == 2, s.Consistency.Conflict == 1)},
		{"周环比", near(s.Delta.Accuracy, 0.1)},
		{"空输入不除零", all(empty.Accuracy == nil, empty.UnhandledRate == nil, empty.Delta.Accuracy == nil)},
		{"counts 键序固定", strings.HasPrefix(marshal(s.Counts), `{"采纳":2,"否掉":2,"范围外另开":1,"存疑未决":1,"没人处理":1,"无法判定":1,"已核无问题":6}`)},
		{"上周无准确率 → 环比 null", ComputeStats(items, &PrevStats{}).Delta.Accuracy == nil},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s：%s", tc.name, marshal(s))
		}
	}
}
