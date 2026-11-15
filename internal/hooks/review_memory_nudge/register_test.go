package review_memory_nudge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 测试自己注入的示例形态。
var testEnv = map[string]string{
	"HARNESS_REVIEW_SINK_PATTERN": `((?:^|/)(review-memory|conventions|code-review-checklist)\.md|(?:^|/)(?:docs|rules)/[^\s'"]+\.md|(CLAUDE|AGENTS)\.md)`,
	"HARNESS_REVIEWER_PATTERN":    `^Agent:.*(review|复核|审查|评审|reviewer)`,
}

func judge(t *testing.T) Judge {
	j, ok := newJudge(config.Load(config.Options{Env: testEnv, Home: "/x"}))
	if !ok {
		t.Fatal("注入了 HARNESS_REVIEW_SINK_PATTERN 却判成没配")
	}
	return j
}

func U(s string) Turn                { return Turn{Role: "user", Text: s} }
func A(s string, tools ...Tool) Turn { return Turn{Role: "assistant", Text: s, Tools: tools} }
func agent(desc string) Tool {
	return Tool{Name: "Agent", Input: map[string]any{"description": desc, "prompt": "x"}}
}
func edit(fp string) Tool         { return Tool{Name: "Edit", Input: map[string]any{"file_path": fp}} }
func tool(name, k, v string) Tool { return Tool{Name: name, Input: map[string]any{k: v}} }
func T(ts ...Turn) []Turn         { return ts }
func longAgo() []Turn {
	out := []Turn{A("r", agent("Review x"))}
	for i := 0; i < 7; i++ {
		out = append(out, U("q"+string(rune('0'+i))), A("a"+string(rune('0'+i))))
	}
	return append(out, U("这个不用改"), A("y"))
}

// 用例表。
func TestVerdict(t *testing.T) {
	j := judge(t)
	cases := []struct {
		name  string
		turns []Turn
		want  string
	}{
		// @positive-control: 用户直接说「记住」、本轮什么都没沉淀 —— 不命中就只可能是本门坏了
		{"「记住」且未沉淀 → 提醒", T(U("记住：草稿状态的记录不校验必填项"), A("好的")), "remember"},
		{"「以后都这样」→ 提醒", T(U("以后都这样写，别再报了"), A("收到")), "remember"},
		{"否掉结论 + 本会话有 review agent → 提醒", T(A("起 reviewer", agent("Review spec for consistency")), U("第 3 条不用改，本来就这样"), A("好")), "reject"},
		{"否掉结论但本会话没有 review agent → 不提醒", T(U("这个不用改"), A("好")), ""},
		{"非 review 类 agent 不算 → 不提醒", T(A("查", agent("Find article URL")), U("不用改了"), A("好")), ""},
		{"本轮改过 review-memory.md → 不提醒", T(U("记住这条"), A("写入", edit("/x/services/order-service/review-memory.md"))), ""},
		{"本轮改过 conventions.md → 不提醒", T(U("记一下，这是工程约定"), A("写入", edit("/x/services/service-b/conventions.md"))), ""},
		{"普通消息 → 不提醒", T(U("点了 继续吧"), A("好")), ""},
		{"空 transcript → 不提醒", nil, ""},
		{"system-reminder 不当用户消息 → 不提醒", T(U("<system-reminder>记住</system-reminder>"), A("x")), ""},
		{"历史「记住」在窗口外 → 不提醒", T(U("记住这条"), A("好"), U("流水线绿了吗"), A("绿了")), ""},
		{"上一轮沉淀过、本轮新「记住」→ 提醒", T(U("记住 A"), A("写", edit("/x/services/a/review-memory.md")), U("再记住 B"), A("好")), "remember"},
		{"较长的「记住」规则 → 提醒", T(U("这条要记住：配置项改名前先确认所有读取方，读取方不在本仓时一律保留旧名"), A("好")), "remember"},
		{"skill 正文注入里有「记住」→ 不提醒", T(U("开始做这个需求"), A("好"), U("Base directory for this skill: /x/dev-flow 记住…"), A("y")), ""},
		{"后台任务通知里有「不用改」→ 不提醒", T(A("r", agent("Review x")), U("<task-notification> 第 3 条不用改 </task-notification>"), A("y")), ""},
		{"会话续接摘要 → 不提醒", T(U("This session is being continued ... 记住 ..."), A("y")), ""},
		{"贴进来的长文 → 不提醒", T(U(strings.Repeat("示例段落文本，", 50)+"本来就这样"), A("y")), ""},
		{"「不修改」不是否掉结论 → 不提醒", T(A("r", agent("Review x")), U("这次不修改接口文档"), A("y")), ""},
		{"「不是问题的关键」→ 不提醒", T(A("r", agent("Review x")), U("性能不是问题的关键"), A("y")), ""},
		{"「不是故意的」→ 不提醒", T(A("r", agent("Review x")), U("这不是故意的"), A("y")), ""},
		{"「不用管」算否掉结论 → 提醒", T(A("r", agent("Review x")), U("这个分支只是试验 不用管"), A("y")), "reject"},
		{"「你记住了吗」是提问 → 不提醒", T(U("你记住了吗"), A("y")), ""},
		{"「记一下进度」不是规则 → 不提醒", T(U("记一下进度"), A("y")), ""},
		{"review agent 太久以前 → 不提醒", longAgo(), ""},
		{"只 Read 了 conventions.md 不算沉淀 → 提醒", T(U("记住这条"), A("读", tool("Read", "file_path", "/x/services/a/conventions.md"))), "remember"},
		{"reviewer prompt 里提到 review-memory.md 不算沉淀 → 提醒", T(U("记住这条"), A("起", Tool{Name: "Agent", Input: map[string]any{"description": "Review", "prompt": "读 review-memory.md"}})), "remember"},
		{"Bash 写 review-memory.md 算沉淀 → 不提醒", T(U("记住这条"), A("写", tool("Bash", "command", "python3 - <<E\nopen('services/a/review-memory.md','w')\nE"))), ""},
		{"写 code-review-checklist.md 也算沉淀（第 2 层）→ 不提醒", T(U("记住这条"), A("写", edit("/x/services/service-b/code-review-checklist.md"))), ""},
		{"会话间转发消息 → 不提醒", T(U("开始"), A("y"), U("Another Claude session sent a message: 记住 X"), A("z")), ""},
		{"注入消息不当窗口起点：用户「记住」后跟一条通知 → 仍提醒", T(U("记住这条"), A("好"), U("<task-notification>done</task-notification>"), A("收到")), "remember"},
	}
	for _, tc := range cases {
		got := ""
		if h := j.Verdict(tc.turns); h != nil {
			got = h.Kind
		}
		if got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
}

// RE2 没有 lookahead / lookbehind：显式实现的词表必须与带断言的正则同判。
func TestLookaroundPorts(t *testing.T) {
	cases := []struct {
		name string
		m    matcher
		in   map[string]bool
	}{
		{"记住(?!了[吗么没]|没)", rememberRe[0], map[string]bool{"记住": true, "记住了": true, "记住了吗": false, "记住没": false, "记住了没？记住这条": true, "记住了么": false}},
		{"记一下(?!进度|上下文)", rememberRe[1], map[string]bool{"记一下": true, "记一下进度": false, "记一下上下文": false, "记一下进度，再记一下规则": true}},
		{"不修(?=句界)", rejectRe[1], map[string]bool{"不修": true, "不修了": true, "不修改": false, "不修 ": true, "不修　": true, "不修吧": true, "不修复": false}},
		{"(?<!不)是故意(的|这么)", rejectRe[6], map[string]bool{"是故意的": true, "不是故意的": false, "就是故意这么写": true, "不是故意的，是故意的": true}},
		{"不(是|算)问题(?=句界)", rejectRe[8], map[string]bool{"不是问题": true, "不算问题。": true, "不是问题的关键": false, "不是问题吧": true}},
	}
	for _, tc := range cases {
		for s, want := range tc.in {
			if tc.m(s) != want {
				t.Errorf("%s on %q：期望 %v", tc.name, s, want)
			}
		}
	}
}

func writeJSONL(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	var sb strings.Builder
	for _, r := range rows {
		b, _ := json.Marshal(r)
		sb.Write(append(b, '\n'))
	}
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func row(typ string, content any, extra ...string) map[string]any {
	r := map[string]any{"type": typ, "message": map[string]any{"role": typ, "content": content}}
	if len(extra) > 0 {
		r["isMeta"] = true
	}
	return r
}

// readTurns 要把 tool_use 解析出来、把 tool_result 行与 isMeta 行跳过，否则判据在真载荷上全失效。
func TestReadTurnsEndToEnd(t *testing.T) {
	j := judge(t)
	tp := writeJSONL(t,
		row("assistant", []any{map[string]any{"type": "tool_use", "name": "Agent", "input": map[string]any{"description": "Review layering docs change"}}}),
		row("user", []any{map[string]any{"type": "tool_result", "content": "report"}}),
		row("user", "第 2 条不用改，有历史原因"),
		row("assistant", []any{map[string]any{"type": "text", "text": "好"}}),
	)
	if h := j.Verdict(ReadTurns(tp)); h == nil || h.Kind != "reject" || !strings.Contains(h.UserMsg, "历史原因") {
		t.Errorf("端到端：jsonl 里的 tool_use 识别为 review agent，tool_result 行不当用户消息，得 %+v", h)
	}
	img := writeJSONL(t,
		row("user", []any{map[string]any{"type": "image", "source": map[string]any{}}, map[string]any{"type": "text", "text": "[Image #1] 记住：可选字段不填默认值"}}),
		row("user", []any{map[string]any{"type": "text", "text": "[Image: source: /tmp/x.png]"}}, "meta"),
		row("assistant", []any{map[string]any{"type": "text", "text": "好"}}),
	)
	if h := j.Verdict(ReadTurns(img)); h == nil || h.Kind != "remember" {
		t.Errorf("带图片的「记住」被 isMeta 行顶掉：%+v", h)
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	tp := writeJSONL(t, row("user", "记住：  草稿\t不校验"), row("assistant", "好"))
	env := map[string]string{"HARNESS_STATE_DIR": filepath.Join(dir, "st")}
	for k, v := range testEnv {
		env[k] = v
	}
	c := config.Load(config.Options{Env: env, Home: dir})
	p := &hookio.Payload{HookEventName: "Stop", SessionID: "s1", TranscriptPath: tp}
	r := run(context.Background(), p, c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "用户消息： 记住： 草稿 不校验") || !strings.Contains(r.Message, "「记住」一条规则") {
		t.Fatalf("第一次应提醒（空白折叠成一个空格），得 %+v", r)
	}
	if r := run(context.Background(), p, c); !r.IsPass() {
		t.Fatalf("同一句只提醒一次，得 %+v", r)
	}
	delete(env, "HARNESS_REVIEW_SINK_PATTERN")
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop", SessionID: "s2", TranscriptPath: tp}, config.Load(config.Options{Env: env, Home: dir})); !r.IsPass() {
		t.Fatalf("没配 reviewSinkPattern → 不生效，得 %+v", r)
	}
	noState := config.Load(config.Options{Env: testEnv, Home: dir})
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop", SessionID: "s3", TranscriptPath: tp}, noState); !r.IsPass() {
		t.Fatalf("没配 stateDir → 不生效，得 %+v", r)
	}
}

func TestNoReviewerPattern(t *testing.T) {
	j, _ := newJudge(config.Load(config.Options{Env: map[string]string{"HARNESS_REVIEW_SINK_PATTERN": "review-memory\\.md"}, Home: "/x"}))
	if h := j.Verdict(T(A("r", agent("Review x")), U("不用改"), A("y"))); h != nil {
		t.Errorf("没配 reviewerPattern → 判据 ② 不生效，得 %+v", h)
	}
	if h := j.Verdict(T(U("记住这条"), A("y"))); h == nil {
		t.Error("没配 reviewerPattern 时「记住」类照常")
	}
}
