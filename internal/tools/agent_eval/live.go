package agent_eval

import (
	"encoding/json"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"time"
)

// The adapter receives no reference answers, assertions, or baseline data.
func live(e *registry.Env, s Suite) (map[string]Snapshot, error) {
	adapter := e.Config.Cmd("knowledge-agent")
	if adapter == "" {
		return nil, toolErr("--live requires HARNESS_CMD_KNOWLEDGE_AGENT")
	}
	out := map[string]Snapshot{}
	for _, c := range s.Cases {
		payload, _ := json.Marshal(map[string]string{"case_id": c.ID, "agent_id": c.AgentID, "question": c.Question})
		// @agent-role: solo 仅采集待测回答，独立的确定性断言负责评分，不修改仓库。
		res, err := e.Config.Runner().Run(e.Ctx, sysexec.Cmd{Path: adapter, Stdin: payload, Timeout: 2 * time.Minute})
		if err != nil {
			return nil, toolErr("live adapter failed: %s", c.ID)
		}
		var snap Snapshot
		if json.Unmarshal(res.Stdout, &snap) != nil || snap.CaseID != c.ID || snap.AgentID != c.AgentID || snap.Answer == nil || snap.ToolCalls == nil {
			return nil, toolErr("invalid live response: %s", c.ID)
		}
		out[c.ID] = snap
	}
	return out, nil
}
