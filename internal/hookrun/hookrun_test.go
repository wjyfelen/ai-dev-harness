package hookrun

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func hook(events []string, honor bool, r hookio.Result) registry.Hook {
	return registry.Hook{Name: "t", Events: events, HonorStopHookActive: honor,
		Run: func(context.Context, *hookio.Payload, *config.Config) hookio.Result { return r }}
}

var on = config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_ENABLE": "t"}})

func TestDispatchProtocol(t *testing.T) {
	bash := `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"x"}}`
	stop := `{"hook_event_name":"Stop"}`
	cases := []struct {
		name   string
		h      registry.Hook
		in     string
		exit   int
		stdout string
		stderr string
	}{
		// @positive-control: 启用 + 事件匹配 + deny → 必有 deny JSON
		{"deny → stdout JSON exit 0", hook([]string{"PreToolUse:Bash"}, false, hookio.Deny("no")), bash, 0, `"permissionDecision":"deny"`, ""},
		{"block → stderr exit 2", hook([]string{"Stop"}, false, hookio.Block("b")), stop, 2, "", "b"},
		{"非 PreToolUse 的 deny 按 block", hook([]string{"Stop"}, false, hookio.Deny("d")), stop, 2, "", "d"},
		{"note → stderr exit 0", hook([]string{"Stop"}, false, hookio.Note("n")), stop, 0, "", "n"},
		{"systemMessage", hook([]string{"Stop"}, false, hookio.SystemMessage("m")), stop, 0, `"systemMessage":"m"`, ""},
		{"matcher 不匹配 → 零输出", hook([]string{"PreToolUse:Edit|Write"}, false, hookio.Deny("no")), bash, 0, "", ""},
		{"事件不匹配 → 零输出", hook([]string{"PostToolUse:Bash"}, false, hookio.Deny("no")), bash, 0, "", ""},
		{"坏载荷 → 零输出", hook([]string{"Stop"}, false, hookio.Block("b")), `{`, 0, "", ""},
		{"stop_hook_active 且声明尊重 → 零输出", hook([]string{"Stop"}, true, hookio.Block("b")), `{"hook_event_name":"Stop","stop_hook_active":true}`, 0, "", ""},
		{"stop_hook_active 但未声明 → 照常", hook([]string{"Stop"}, false, hookio.Block("b")), `{"hook_event_name":"Stop","stop_hook_active":true}`, 2, "", "b"},
	}
	for _, tc := range cases {
		o := Dispatch(context.Background(), tc.h, strings.NewReader(tc.in), on)
		if o.Exit != tc.exit || !contains(o.Stdout, tc.stdout) || !contains(o.Stderr, tc.stderr) || o.Panic != nil {
			t.Errorf("%s：得 exit=%d stdout=%s stderr=%s", tc.name, o.Exit, o.Stdout, o.Stderr)
		}
	}
}

func contains(b []byte, sub string) bool {
	if sub == "" {
		return len(b) == 0
	}
	return strings.Contains(string(b), sub)
}

func TestDisabledAndPanic(t *testing.T) {
	h := hook([]string{"Stop"}, false, hookio.Block("b"))
	off := config.Load(config.Options{Env: map[string]string{"HARNESS_SELF_TEST": "1"}})
	if o := Dispatch(context.Background(), h, strings.NewReader(`{"hook_event_name":"Stop"}`), off); o.Exit != 0 || len(o.Stderr) != 0 {
		t.Fatalf("未启用必须零输出：%+v", o)
	}
	h.Run = func(context.Context, *hookio.Payload, *config.Config) hookio.Result { panic("boom") }
	o := Dispatch(context.Background(), h, strings.NewReader(`{"hook_event_name":"Stop"}`), on)
	if o.Panic == nil || o.Exit != 0 || len(o.Stdout)+len(o.Stderr) != 0 {
		t.Fatalf("panic → 零输出 exit 0，且把 panic 交给调用方：%+v", o)
	}
}

func TestDenyJSONShape(t *testing.T) {
	var m map[string]map[string]string
	if err := json.Unmarshal(hookio.DenyJSON("", "r"), &m); err != nil || m["hookSpecificOutput"]["hookEventName"] != "PreToolUse" {
		t.Fatalf("deny JSON 形态：%v %v", m, err)
	}
}
