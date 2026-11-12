package hookio

import (
	"path/filepath"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
)

func TestParse(t *testing.T) {
	p, err := Parse([]byte(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls","n":1},"extra":true}`))
	if err != nil || p.Command() != "ls" || p.Input("n") != "" || p.Raw["extra"] != true {
		t.Fatalf("解析：%+v %v", p, err)
	}
	if _, err := Parse([]byte(`{`)); err == nil {
		t.Fatal("坏载荷应报错")
	}
	var nilP *Payload
	if nilP.Input("x") != "" {
		t.Fatal("nil 载荷取字段不 panic")
	}
}

func TestOncePerSession(t *testing.T) {
	dir := t.TempDir()
	// @positive-control: 第一次必须返回 true，否则提醒类钩子永远不提醒
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_STATE_DIR": dir}})
	if !OncePerSession(c, "h", "s/1", "sig") || OncePerSession(c, "h", "s/1", "sig") || !OncePerSession(c, "h", "s/1", "other") {
		t.Fatal("同一会话同一签名只一次")
	}
	if got := SessionFile(filepath.Join(dir, "h"), "s/1"); filepath.Base(got) != "s_1.json" {
		t.Fatalf("session_id 要净化：%s", got)
	}
	if OncePerSession(config.Load(config.Options{Env: map[string]string{}}), "h", "s", "sig") {
		t.Fatal("没配 stateDir → 不生效")
	}
}
