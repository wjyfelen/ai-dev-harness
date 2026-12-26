package knowledge_map

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

type proposal struct {
	Base     string `json:"base"`
	Impact   update `json:"impact"`
	Draft    string `json:"draft,omitempty"`
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

func request(e *registry.Env, name string, p proposal) ([]byte, error) {
	cmd := e.Config.Cmd(name)
	if cmd == "" {
		return nil, fmt.Errorf("%s adapter required", name)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	result, err := e.Config.Runner().Run(e.Ctx, sysexec.Cmd{Path: cmd, Stdin: data, Timeout: 10 * time.Minute})
	if err != nil {
		return nil, fmt.Errorf("%s failed", name)
	}
	return result.Stdout, nil
}

// Drafts and review verdicts are untrusted data. Never execute or apply the returned patch.
func propose(e *registry.Env, base string) (any, bool, error) {
	result, blocked, err := analyze(e, base)
	if err != nil {
		return nil, false, err
	}
	p := proposal{Base: base, Impact: result.(update)}
	if len(p.Impact.Files) == 0 && !blocked {
		return p, false, nil
	}
	// @agent-role: draft Prepare a knowledge-only diff in the configured read-only workspace.
	draft, err := request(e, "knowledge-draft", p)
	if err != nil {
		return nil, false, err
	}
	p.Draft = strings.TrimSpace(string(draft))
	if p.Draft == "" {
		return nil, false, fmt.Errorf("empty draft")
	}
	// @agent-role: review Independently check evidence and ownership before proposing a change.
	verdict, err := request(e, "knowledge-review", p)
	if err != nil {
		return p, true, err
	}
	var v struct{ Decision, Reason string }
	if json.Unmarshal(verdict, &v) != nil || strings.TrimSpace(v.Reason) == "" {
		return nil, false, fmt.Errorf("invalid review result")
	}
	p.Decision, p.Reason = v.Decision, v.Reason
	return p, blocked || v.Decision != "approve", nil
}
