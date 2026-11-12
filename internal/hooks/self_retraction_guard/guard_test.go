package self_retraction_guard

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

func T(pairs ...[2]string) []Turn {
	out := make([]Turn, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, Turn{Role: p[0], Text: p[1]})
	}
	return out
}

func u(s string) [2]string { return [2]string{"user", s} }
func a(s string) [2]string { return [2]string{"assistant", s} }

// 用例表；与生产路径一致，跑 Verdict(LastTurn(...))。
func TestVerdict(t *testing.T) {
	cases := []struct {
		name  string
		turns []Turn
		want  bool
	}{
		// @positive-control: 纯追问 → 宣布自己判断错了。不命中就只可能是本门没接上。
		{"纯追问 → 宣布自己判断错了", T(a("这个页面是只读的，加缓存没必要"),
			u("这个页面是只读的，加缓存没必要 ---- 为什么没必要"), a("**我这个判断是错的**，应该加缓存")), true},
		{"用户明确说我错了 → 不提醒", T(u("你这个逻辑不对吧 页面每秒都在刷新"), a("你说得对，我这个判断是错的")), false},
		{"追问里带了新事实（代码位置）→ 不提醒", T(u("你确定吗？internal/page/view.go:42 里明明有写操作"), a("我这个结论错了，按你给的这行改")), false},
		{"追问里带了新事实（查到的数据）→ 不提醒", T(u("是不是搞反了，表里本来就是默认值"), a("我错了，确实反了")), false},
		{"纯追问但我没撤回 → 不提醒", T(u("为什么没必要"), a("因为这个页面的数据一天只变一次，理由如下")), false},
		{"连续叹号/问号 = 明确纠错 → 不提醒", T(u("不是这样 ！！！"), a("我错了，重新来")), false},
		{"前面没有用户消息 → 不提醒", T(a("我上一轮的结论撤回")), false},
		{"system-reminder 不当用户消息 → 不提醒", T(u("<system-reminder>为什么没必要</system-reminder>"), a("我这个判断是错的")), false},
		{"「纠过头」也算显式自我推翻", T(u("那应该就不需要缓存了 是吧"), a("对，不需要。而且这说明我上一轮纠过头了")), true},
		{"空 transcript → 不提醒", nil, false},
		// @positive-control: 窗口必须是「最后一条用户消息之后」，更早的命中不该再报
		{"更早的命中落在窗口外 → 不提醒", T(u("那应该就不需要缓存了 是吧"), a("对，不需要。而且这说明我上一轮纠过头了"),
			u("field_a 整列覆盖是什么意思"), a("是 review 提出来的范围外发现，机制是整列覆盖")), false},
		{"同一轮里撤回 → 照样提醒", T(u("为什么没必要"), a("我这个判断是错的")), true},
		{"引用行里出现措辞 → 不提醒", T(u("这个门能命中么"), a("> Stop 时扫本轮输出里的自我推翻词，若只是疑问句 → 提醒")), false},
		{"行内代码里出现措辞 → 不提醒", T(u("这个判据是什么"), a("词表是 `我这个判断是错的` / `我错了` / `纠过头` 这几条")), false},
	}
	for _, tc := range cases {
		if got := len(Verdict(LastTurn(tc.turns))) > 0; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestLastTurnWindow(t *testing.T) {
	cases := []struct {
		name  string
		turns []Turn
		want  int
	}{
		{"取最后一条用户消息起算", T(u("a"), a("b"), u("c"), a("d")), 2},
		{"没有用户消息 → 空窗口", T(a("x")), 0},
		{"system-reminder 不算用户消息", T(u("real"), a("y"), u("<system-reminder>x</system-reminder>")), 3},
	}
	for _, tc := range cases {
		if got := len(LastTurn(tc.turns)); got != tc.want {
			t.Errorf("窗口·%s：期望 %d 实得 %d", tc.name, tc.want, got)
		}
	}
	full := T(u("为什么没必要"), a("我这个判断是错的"), u("这个是什么意思"), a("是 review 提的，机制是整列覆盖"))
	if len(Verdict(LastTurn(full))) != 0 || len(Verdict(full)) != 1 {
		t.Error("端到端窗口：整份该有 1 个命中、最近一轮该有 0 个")
	}
	one := Verdict(LastTurn(T(u("为什么没必要"), a("我这个判断是错的"))))
	if len(one) != 1 || one[0].UserMsg == "" || one[0].RetractLine == "" {
		t.Errorf("命中项要带上问了什么 / 撤回了什么，得 %+v", one)
	}
}

// RE2 没有 lookbehind / lookahead：显式实现的两条词表必须与带断言的正则同判。
func TestLookaroundPorts(t *testing.T) {
	q := notPrecededBy("对吧", "不")
	for s, want := range map[string]bool{"是这样对吧": true, "不对吧": false, "不对吧，是对吧": true} {
		if q(s) != want {
			t.Errorf("(?<!不)对吧 on %q：期望 %v", s, want)
		}
	}
	for s, want := range map[string]bool{
		"不对": true, "不对，": true, "不对吧": true, "不对啊！": true, "这样不对 a": true,
		"对不对": false, "不对劲": false, "不对吧哈": false, "对不对？不对。": true,
	} {
		if buDui(s) != want {
			t.Errorf("buDui(%q)：期望 %v", s, want)
		}
	}
}

func TestRunOncePerSession(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "t.jsonl")
	lines := []map[string]any{
		{"type": "user", "message": map[string]any{"role": "user", "content": "为什么没必要"}},
		{"type": "assistant", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": "我这个判断是错的"}}}},
	}
	var sb strings.Builder
	for _, l := range lines {
		b, _ := json.Marshal(l)
		sb.Write(append(b, '\n'))
	}
	if err := os.WriteFile(tp, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &hookio.Payload{HookEventName: "Stop", SessionID: "s1", TranscriptPath: tp}
	noState := config.Load(config.Options{Env: map[string]string{}, Home: dir})
	if r := run(context.Background(), p, noState); !r.IsPass() {
		t.Fatalf("没配 stateDir 应放行，得 %+v", r)
	}
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_STATE_DIR": filepath.Join(dir, "st")}, Home: dir})
	if r := run(context.Background(), p, c); r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "§8a") {
		t.Fatalf("第一次应提醒，得 %+v", r)
	}
	if r := run(context.Background(), p, c); !r.IsPass() {
		t.Fatalf("同一撤回句同一会话只提醒一次，第二次得 %+v", r)
	}
}
