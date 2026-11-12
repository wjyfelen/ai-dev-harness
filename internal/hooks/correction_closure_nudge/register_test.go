package correction_closure_nudge

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

func emptyConfig() *config.Config {
	return config.Load(config.Options{Env: map[string]string{}, Home: "/nonexistent-home"})
}

// 用例表（词表分类 + transcript 解析），并补边界。
func TestClassify(t *testing.T) {
	k := NewClassifier(emptyConfig())
	cases := []struct{ name, msg, want string }{
		// @positive-control: 明确纠错句必然判 strong —— 不命中只可能是词表或分类坏了
		{"明确纠错 → strong", "你这里写错了，阈值不是这个", "strong"},
		{"连续问号 → strong", "这个为什么没改？？？", "strong"},
		{"弱特征单条 → 不算", "这段是什么意思", ""},
		{"弱特征叠加两条 → weak", "没看懂，是不是应该先查库", "weak"},
		{"否定方案是决策不是纠错 → 不算", "不用这个方案，你这里写错了也无所谓", ""},
		{"普通提问 → 不算", "帮我看下这个接口的调用方", ""},
		// 补充边界
		{"「不对啊，」带标点 → strong", "不对啊，这里应该是 3", "strong"},
		{"「不对」后面没标点 → 不算强特征", "不对劲", ""},
		{"两个叹号不够 → 不算", "快点！！", ""},
		{"同一弱词出现两次只算一条", "没懂没懂", ""},
	}
	for _, tc := range cases {
		if got := k.Classify(tc.msg); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
}

func TestClassifierConfigExtends(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "c.json")
	writeFile(t, conf, `{"correctionStrongPatterns":["离谱","(?=bad)"],"correctionExcludePatterns":["随口一说"]}`)
	k := NewClassifier(config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_CONFIG": conf}, Home: dir}))
	if k.Classify("这也太离谱了") != "strong" {
		t.Error("配置追加的强特征应生效")
	}
	if k.Classify("随口一说，你写错了") != "" {
		t.Error("配置追加的排除词应生效")
	}
	if len(k.Strong) != len(defaultStrong)+1 {
		t.Errorf("RE2 编译不过的条目应跳过，得 %d 条", len(k.Strong))
	}
}

func TestScanUserMessages(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "t.jsonl")
	writeFile(t, tp, strings.Join([]string{
		jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "你这里写错了"}}),
		jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "<system-reminder>写错了</system-reminder>"}}}}),
		jsonLine(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": "我写错了"}}),
		"not json",
		jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Caveat: 写错了"}}),
		jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{"甲", map[string]any{"type": "text", "text": "乙"}}}}),
		jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "  " + strings.Repeat("长", 250) + "  "}}),
	}, "\n"))
	got := ScanUserMessages(tp)
	want := []string{"你这里写错了", "甲 乙", strings.Repeat("长", 200)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("transcript 只取用户消息、跳过 system-reminder / Caveat 与坏行、数组以空格拼接、按字截 200：得 %q", got)
	}
	if got := ScanUserMessages(filepath.Join(dir, "missing.jsonl")); len(got) != 0 {
		t.Errorf("transcript 读不到 → 空，得 %q", got)
	}
}

// 端到端：真 git 仓里的台账 + 真 transcript，走 SessionStart → Stop。
func TestRunEndToEnd(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "std")
	ledger := filepath.Join(repo, "docs", "ledger.md")
	writeFile(t, ledger, "# 台账\n")
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init")
	tp := filepath.Join(root, "t.jsonl")
	writeFile(t, tp, jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "你这里写错了，阈值不对"}}))

	future := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	env := map[string]string{"HARNESS_STATE_DIR": filepath.Join(root, "st"), "HARNESS_LEDGER_PATH": ledger, "HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH")}
	mk := func(now time.Time, e map[string]string) *config.Config {
		return config.Load(config.Options{Env: e, Home: root, Now: func() time.Time { return now },
			Runner: &testkit.TrapRunner{Log: &testkit.NetLog{}, Who: Name}})
	}
	ctx := context.Background()
	start := &hookio.Payload{HookEventName: "SessionStart", SessionID: "s1"}
	stop := &hookio.Payload{HookEventName: "Stop", SessionID: "s1", TranscriptPath: tp}

	c := mk(future, env)
	run(ctx, start, c)
	r := run(ctx, stop, c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "[强] 你这里写错了") || !strings.Contains(r.Message, "本轮有 1 处") {
		t.Fatalf("纠正 + 台账没动 → 应提醒，得 %+v", r)
	}
	if r := run(ctx, stop, c); !r.IsPass() {
		t.Fatalf("一个会话最多吵一次，得 %+v", r)
	}

	// 会话起点早于台账最新 commit → 已经记账了
	past := mk(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), env)
	run(ctx, &hookio.Payload{HookEventName: "SessionStart", SessionID: "s2"}, past)
	if r := run(ctx, &hookio.Payload{HookEventName: "Stop", SessionID: "s2", TranscriptPath: tp}, past); !r.IsPass() {
		t.Fatalf("台账在会话起点后有新 commit → 放行，得 %+v", r)
	}

	// 台账工作区脏 → 已经在记账
	writeFile(t, ledger, "# 台账\n- 新增一行\n")
	run(ctx, &hookio.Payload{HookEventName: "SessionStart", SessionID: "s3"}, c)
	if r := run(ctx, &hookio.Payload{HookEventName: "Stop", SessionID: "s3", TranscriptPath: tp}, c); !r.IsPass() {
		t.Fatalf("台账工作区脏 → 放行，得 %+v", r)
	}
	gitT(t, repo, "checkout", "-q", "--", ".")

	assertPassWithout(t, ctx, mk, future, env, stop)
}

// 缺任一依赖（stateDir / ledgerPath / 台账文件 / git）→ 静默。
func assertPassWithout(t *testing.T, ctx context.Context, mk func(time.Time, map[string]string) *config.Config,
	now time.Time, env map[string]string, stop *hookio.Payload) {
	t.Helper()
	cases := []struct {
		name string
		edit func(map[string]string)
	}{
		{"没配 stateDir", func(e map[string]string) { delete(e, "HARNESS_STATE_DIR") }},
		{"没配 ledgerPath", func(e map[string]string) { delete(e, "HARNESS_LEDGER_PATH") }},
		{"台账文件不存在", func(e map[string]string) { e["HARNESS_LEDGER_PATH"] = e["HARNESS_LEDGER_PATH"] + ".missing" }},
		{"没配 git", func(e map[string]string) { delete(e, "HARNESS_CMD_GIT") }},
	}
	for i, tc := range cases {
		e := map[string]string{}
		for k, v := range env {
			e[k] = v
		}
		tc.edit(e)
		p := *stop
		p.SessionID = "off" + string(rune('a'+i))
		if r := run(ctx, &p, mk(now, e)); !r.IsPass() {
			t.Errorf("%s → 应静默，得 %+v", tc.name, r)
		}
	}
}

func TestMessageKeepsLastFive(t *testing.T) {
	var hits [][2]string
	for i := 0; i < 7; i++ {
		hits = append(hits, [2]string{"msg" + string(rune('A'+i)), "weak"})
	}
	m := message(hits)
	if strings.Contains(m, "msgA") || strings.Contains(m, "msgB") || !strings.Contains(m, "[弱] msgG") || !strings.Contains(m, "本轮有 7 处") {
		t.Errorf("只列最后 5 条、计数用全部：%s", m)
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func jsonLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
