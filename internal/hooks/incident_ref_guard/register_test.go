package incident_ref_guard

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 测试自己注入的示例形态。
var testEnv = map[string]string{
	"HARNESS_LOG_COMMAND_PATTERN": `(^|[;|&]\s*)(\./|/)?\S*tool-b\b`,
	"HARNESS_VERSION_PATTERN":     `app_version|\bv\d+\.\d+\.\d+\b`,
}

func load(env map[string]string) *config.Config {
	return config.Load(config.Options{Env: env, Home: "/nonexistent-home"})
}

func seq(j judge, cmds []string) []bool {
	var st State
	out := make([]bool, 0, len(cmds))
	for _, c := range cmds {
		var w bool
		st, w = j.decide(st, c)
		out = append(out, w)
	}
	return out
}

// 用例表，并补边界。
func TestDecide(t *testing.T) {
	j := newJudge(load(testEnv))
	cases := []struct {
		name string
		cmds []string
		want []bool
	}{
		// @positive-control: 「查完日志就读 master」必然提醒；不提醒只可能是本门坏了
		{"查完日志就读 master → 提醒", []string{"tools/tool-b --service x --last 30m", "git show origin/master:apis.go"}, []bool{false, true}},
		{"取过事发版本再读 master → 不提醒", []string{"tools/tool-b --service x", "echo app_version=v1.2.3", "git show origin/master:apis.go"}, []bool{false, false, false}},
		{"没查过日志，直接读 master → 不提醒（不是在排障）", []string{"git show origin/master:apis.go"}, []bool{false}},
		{"一个会话只吵一次", []string{"tools/tool-b --service x", "git show origin/master:a.go", "git show origin/master:b.go"}, []bool{false, true, false}},
		{"读的是别的 ref（事发版本 tag）→ 不提醒", []string{"tools/tool-b --service x", "git show v1.2.3:apis.go"}, []bool{false, false}},
		{"grep 模式里出现日志工具名 → 不算查过日志，不提醒", []string{`grep -n "tool-b|日志查询套路" README.md`, "git show origin/main:a.md"}, []bool{false, false}},
		{"回显里提到日志工具 → 同样不算", []string{`echo "下一步跑 tool-b"`, "git show origin/master:a.go"}, []bool{false, false}},
		// 补充边界
		{"git -C 形态读 main 也算", []string{"./tool-b --x", "git -C /r show origin/main:a.go"}, []bool{false, true}},
		{"同一条命令里查日志又读 master → 当场提醒", []string{"tool-b; git show origin/master:a.go"}, []bool{true}},
	}
	for _, tc := range cases {
		if got := seq(j, tc.cmds); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestDefaults(t *testing.T) {
	j := newJudge(load(map[string]string{}))
	if got := seq(j, []string{"tools/tool-b", "git show origin/master:a.go"}); got[1] {
		t.Error("没配 logCommandPattern 应永不命中")
	}
	for s, want := range map[string]bool{"build_version=1": true, "Version: 3": true, "v1.2.3": true, "git show origin/master:a.go": false} {
		if j.version.MatchString(s) != want {
			t.Errorf("默认 versionPattern 判 %q 应为 %v", s, want)
		}
	}
	jr := newJudge(load(map[string]string{"HARNESS_LOG_COMMAND_PATTERN": "^lq", "HARNESS_GIT_REMOTE": "up", "HARNESS_DEFAULT_BRANCH": "trunk"}))
	if got := seq(jr, []string{"lq x", "git show origin/master:a.go", "git show up/trunk:a.go"}); !reflect.DeepEqual(got, []bool{false, false, true}) {
		t.Errorf("远端名 / 主干名来自配置，得 %v", got)
	}
}

func TestRunState(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"HARNESS_STATE_DIR": filepath.Join(dir, "st")}
	for k, v := range testEnv {
		env[k] = v
	}
	c := load(env)
	p := func(cmd string) *hookio.Payload {
		return &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", SessionID: "s/1", ToolInput: map[string]any{"command": cmd}}
	}
	ctx := context.Background()
	if r := run(ctx, p("tools/tool-b --x"), c); !r.IsPass() {
		t.Fatalf("查日志本身不提醒，得 %+v", r)
	}
	r := run(ctx, p("git show origin/master:a.go"), c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "`origin/<主干>`") {
		t.Fatalf("跨调用记住「查过日志」后应提醒，得 %+v", r)
	}
	if r := run(ctx, p("git show origin/master:b.go"), c); !r.IsPass() {
		t.Fatalf("一个会话只吵一次，得 %+v", r)
	}
	if r := run(ctx, p(""), c); !r.IsPass() {
		t.Fatal("空命令放行")
	}
	noState := load(testEnv)
	run(ctx, p("tools/tool-b"), noState)
	if r := run(ctx, p("git show origin/master:a.go"), noState); !r.IsPass() {
		t.Fatalf("没配 stateDir 应放行，得 %+v", r)
	}
}
