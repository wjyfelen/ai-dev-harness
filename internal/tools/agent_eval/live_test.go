package agent_eval

import (
	"context"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"strings"
	"testing"
)

type liveRunner struct{ t *testing.T }

func (r liveRunner) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if strings.Contains(string(c.Stdin), "secret") || !strings.Contains(string(c.Stdin), "test-question") {
		r.t.Fatal("unexpected adapter request")
	}
	return sysexec.Result{Stdout: []byte(`{"case_id":"q","agent_id":"a","answer":"ok","tool_calls":[]}`)}, nil
}
func TestLive(t *testing.T) {
	s := Suite{Cases: []Case{{ID: "q", AgentID: "a", Question: "test-question", ExpectedBehavior: "secret"}}}
	cfg := config.Options{Env: map[string]string{}, Runner: liveRunner{t}}
	e := &registry.Env{Config: config.Load(cfg)}
	if _, err := live(e, s); err == nil {
		t.Fatal("must require adapter")
	}
	cfg.Env["HARNESS_CMD_KNOWLEDGE_AGENT"] = "example"
	e.Config = config.Load(cfg)
	out, err := live(e, s)
	if err != nil || len(out) != 1 {
		t.Fatal(out, err)
	}
}
