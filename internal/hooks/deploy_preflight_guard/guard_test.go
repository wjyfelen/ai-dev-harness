package deploy_preflight_guard

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 测试注入的示例形态。
const (
	deployPat    = `(?:^|[\n;&|(]\s*)\S*deploy-cmd\s+deploy\b`
	preflightPat = `(?:^|[\n;&|(]\s*)\S*deploy-cmd\s+(?:status|check)\b|(?:^|[\n;&|(]\s*)\S*env-status\b`
	deployCmd    = "deploy-cmd deploy test-1 --branch feat/x"
)

func newCfg(t *testing.T, withPatterns bool) *config.Config {
	env := map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": filepath.Join(t.TempDir(), "none.json"),
		"HARNESS_STATE_DIR": t.TempDir()}
	if withPatterns {
		env["HARNESS_DEPLOY_COMMAND_PATTERN"] = deployPat
		env["HARNESS_DEPLOY_PREFLIGHT_PATTERN"] = preflightPat
	}
	return config.Load(config.Options{Env: env})
}

func runSeq(c *config.Config, sid string, cmds []string) []bool {
	out := make([]bool, 0, len(cmds))
	for _, cmd := range cmds {
		p := &hookio.Payload{SessionID: sid, HookEventName: "PreToolUse", ToolName: "Bash",
			ToolInput: map[string]any{"command": cmd}}
		out = append(out, run(context.Background(), p, c).Kind == hookio.KindDeny)
	}
	return out
}

// 用例表（走真实状态文件），并补边界。
func TestSequences(t *testing.T) {
	cases := []struct {
		name string
		cmds []string
		want []bool
	}{
		// @positive-control: 「没查现状就部署」必然拦；不拦只可能是本门坏了。
		{"没查现状就部署 → 拦", []string{deployCmd}, []bool{true}},
		{"查过环境现状再部署 → 放行", []string{"env-status --env test-1", deployCmd}, []bool{false, false}},
		{"查过 status 再部署 → 放行", []string{"deploy-cmd status test-1", deployCmd}, []bool{false, false}},
		{"拦过一次，再跑同样的 → 放行", []string{deployCmd, deployCmd}, []bool{true, false}},
		{"只是查状态，不是部署 → 不拦", []string{"deploy-cmd status test-1"}, []bool{false}},
		{"别的命令里出现 deploy 字样 → 不拦", []string{`git commit -m "deploy 文档更新"`}, []bool{false}},
		// ── 补充边界 ──
		{"&& 后的部署也认 → 拦", []string{"cd x && deploy-cmd deploy t"}, []bool{true}},
		{"同一条里先查后部署 → 放行", []string{"env-status; deploy-cmd deploy t"}, []bool{false}},
	}
	c := newCfg(t, true)
	for i, tc := range cases {
		if got := runSeq(c, "s"+string(rune('a'+i)), tc.cmds); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestDisabledAndIsolation(t *testing.T) {
	if got := runSeq(newCfg(t, false), "s", []string{deployCmd}); got[0] {
		t.Error("没配部署形态应不拦")
	}
	noState := config.Load(config.Options{Env: map[string]string{"HOME": t.TempDir(),
		"HARNESS_HOOKS_CONFIG": "/nonexistent", "HARNESS_DEPLOY_COMMAND_PATTERN": deployPat}})
	if got := runSeq(noState, "s", []string{deployCmd}); got[0] {
		t.Error("没配 stateDir 应不拦")
	}
	c := newCfg(t, true)
	if !reflect.DeepEqual(runSeq(c, "s1", []string{deployCmd}), []bool{true}) ||
		!reflect.DeepEqual(runSeq(c, "s2", []string{deployCmd}), []bool{true}) {
		t.Error("不同会话的 deny 记账应互相独立")
	}
	if got := runSeq(c, "s3", []string{""}); got[0] {
		t.Error("空命令应放行")
	}
}
