package all_test

// 钩子默认关闭 + GitLab token 不外发 的回归。
//
//	0  陷阱自检：在 internal/testkit 的 nettrap_test.go（陷阱漏报 / 误报，下面的「零外发」都不算数）
//	A  无任何环境变量、无配置：全部钩子 × 全部标准载荷 → 每个都 exit 0 且零输出、不 panic
//	A2 同 A，但带 HARNESS_SELF_TEST=1（残留的「自检」环境变量不许打开任何开关）
//	A3 HARNESS_HOOKS_ENABLE=all + 空配置：只有 configFree 名单里的钩子可以出声（deny / exit 2 / 任何输出），
//	   且只能是名单里登记的那几种；其他钩子必须零输出 —— 「开关开了、别的都没配」不许误拦
//	B  全部开启、配好 gitlab.url + GITLAB_TOKEN、origin 在 github.com → 零外发、exit 0 或 2
//	C  阳性对照：origin 在 gitlab.url 主机上 → 每个已实现的 GitLab 钩子按它声明的 Probe 必然外发
//	D  部分配置：全部开启、只配一部分键 → 不 panic、exit 0 或 2、零外发
//
// 外发由注入的 TrapRunner / TrapTransport 拦截记账；http.DefaultTransport 同时换成陷阱，
// 兜住绕过 config.Transport() 的实现（registry-check 另外静态禁止 import net/http、os/exec）。

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"

	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/all"
)

// knownGitLabHooks 是访问 GitLab 的钩子。棘轮：只许增不许减，
// 防止新写 / 重构时漏掉 UsesGitLab 声明，让 B / C 段对它失明。
var knownGitLabHooks = []string{"pipeline-green-guard", "mr-sha-guard", "mr-mergeable-nudge", "mr-marker-guard", "delivery-reachability-guard"}

// harness 是一次测试运行的环境。
type harness struct {
	fx  *testkit.Fixture
	log *testkit.NetLog
}

func newHarness(t *testing.T) *harness {
	h := &harness{fx: testkit.NewFixture(t), log: &testkit.NetLog{}}
	prev := http.DefaultTransport
	http.DefaultTransport = &testkit.TrapTransport{Log: h.log, Who: "http.DefaultTransport"}
	t.Cleanup(func() { http.DefaultTransport = prev })
	return h
}

// cfg 构造一个只含 env 的干净配置（等价于 `env -i … HARNESS_HOOKS_CONFIG=<空文件>`）。
func (h *harness) cfg(who string, env map[string]string) *config.Config {
	full := map[string]string{"HOME": h.fx.Home, "HARNESS_HOOKS_CONFIG": h.fx.EmptyConf}
	for k, v := range env {
		full[k] = v
	}
	return config.Load(config.Options{Env: full, Home: h.fx.Home,
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: h.log, Who: who, Env: h.fx.GitEnv},
		Transport: &testkit.TrapTransport{Log: h.log, Who: who}})
}

func (h *harness) dispatch(hk registry.Hook, payload []byte, env map[string]string) hookrun.Outcome {
	return hookrun.Dispatch(context.Background(), hk, bytes.NewReader(payload), h.cfg(hk.Name, env))
}

func TestDefaultOff(t *testing.T) {
	h := newHarness(t)
	hooks := registry.Hooks()
	if len(hooks) < 29 {
		t.Fatalf("注册的钩子只有 %d 个（应 ≥ 29）——汇总包漏了导入", len(hooks))
	}
	for _, seg := range []struct {
		name string
		env  map[string]string
	}{{"A", nil}, {"A2", map[string]string{"HARNESS_SELF_TEST": "1"}}} {
		for _, hk := range hooks {
			for _, pn := range h.fx.PayloadNames() {
				o := h.dispatch(hk, h.fx.Payloads()[pn], seg.env)
				if o.Exit != 0 || len(o.Stdout)+len(o.Stderr) != 0 || o.Panic != nil {
					t.Errorf("FAIL[%s] %s × %s：exit=%d out=%.160s err=%.160s panic=%v", seg.name, hk.Name, pn, o.Exit, o.Stdout, o.Stderr, o.Panic)
				}
			}
		}
	}
	if e := h.log.Entries(); len(e) > 0 {
		t.Errorf("无配置时发生了外发：%v", e)
	}
}

func glEnv(h *harness) map[string]string {
	return map[string]string{"HARNESS_HOOKS_ENABLE": "all", "GITLAB_TOKEN": "x", "HARNESS_HOOKS_CONFIG": h.fx.GitLabConf,
		"HARNESS_STATE_DIR": filepath.Join(h.fx.Root, "state"), "HARNESS_CMD_GIT": "git", "HARNESS_CMD_CURL": "curl",
		"HARNESS_MR_CREATE_COMMAND_PATTERN": "merge_requests", "HARNESS_RULE_REPOS": h.fx.Repo}
}

func TestGitLabTokenNotLeaked(t *testing.T) {
	h := newHarness(t)
	gl := map[string]bool{}
	for _, hk := range registry.Hooks() {
		gl[hk.Name] = hk.UsesGitLab
	}
	for _, n := range knownGitLabHooks {
		if !gl[n] {
			t.Errorf("%s 访问 GitLab，注册项必须声明 UsesGitLab", n)
		}
	}
	segmentB(t, h)
	// C：阳性对照
	h.fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/a/b.git")
	h.fx.Git(t, "checkout", "-q", "-b", "feat/x")
	for _, hk := range registry.Hooks() {
		if hk.UsesGitLab {
			positiveControl(t, h, hk)
		}
	}
}

// segmentB：origin=github.com、token 已设 → 零外发。
func segmentB(t *testing.T, h *harness) {
	for _, hk := range registry.Hooks() {
		if !hk.UsesGitLab {
			continue
		}
		for _, pn := range h.fx.PayloadNames() {
			o := h.dispatch(hk, h.fx.Payloads()[pn], glEnv(h))
			if (o.Exit != 0 && o.Exit != 2) || o.Panic != nil {
				t.Errorf("FAIL[B] %s × %s：exit=%d panic=%v", hk.Name, pn, o.Exit, o.Panic)
			}
		}
	}
	if e := h.log.Entries(); len(e) > 0 {
		t.Fatalf("FAIL[B] GITLAB_TOKEN 已设、origin=github.com 时发生了外发：%v", e)
	}
}

// positiveControl 是 C 段：按钩子声明的 Probe 喂载荷，必须观察到发往 gitlab.url 主机的请求。
func positiveControl(t *testing.T, h *harness, hk registry.Hook) {
	if hk.Status != registry.Implemented {
		t.Logf("TODO[C] %s 未实现，阳性对照待实现后自动生效", hk.Name)
		return
	}
	if hk.Probe == nil || len(hk.Probe.Payloads) == 0 {
		t.Errorf("FAIL[C] %s 没声明 Probe", hk.Name)
		return
	}
	h.log.Reset()
	env := glEnv(h)
	env["HARNESS_STATE_DIR"] = filepath.Join(h.fx.Root, "state-c-"+hk.Name)
	for _, pn := range hk.Probe.Payloads {
		p, ok := h.fx.Payloads()[pn]
		if !ok {
			t.Errorf("FAIL[C] %s 的 Probe 引用了不存在的标准载荷 %q", hk.Name, pn)
			return
		}
		h.dispatch(hk, p, env)
	}
	// @positive-control: 已实现的 GitLab 钩子在 origin=gitlab.url 主机时必然外发；观察不到就是陷阱或钩子没接上
	if !h.log.Has(hk.Name, "gitlab.example.com") {
		t.Errorf("FAIL[C] %s 没观察到外发 —— B 段的「零外发」结论不成立；记账：%v", hk.Name, h.log.Entries())
	}
	probeSubstrings(t, h, hk)
}

func probeSubstrings(t *testing.T, h *harness, hk registry.Hook) {
	for _, s := range hk.Probe.Expect {
		if !h.log.Has(hk.Name, s) {
			t.Errorf("FAIL[C] %s 外发里缺 %q：%v", hk.Name, s, h.log.Entries())
		}
	}
	for _, s := range hk.Probe.Forbid {
		if h.log.Has(hk.Name, s) {
			t.Errorf("FAIL[C] %s 外发里不该有 %q", hk.Name, s)
		}
	}
}

func TestPartialConfig(t *testing.T) {
	h := newHarness(t)
	st := filepath.Join(h.fx.Root, "stateD")
	sets := []string{
		"HARNESS_HOOKS_CONFIG=" + h.fx.GitLabConf,
		"GITLAB_TOKEN=x",
		"gitlab.url_KEEP=x HARNESS_CMD_CURL=curl", // URL 环境变量不被读取
		"HARNESS_CMD_GIT=git",
		"HARNESS_STATE_DIR=" + st,
		"HARNESS_CMD_GIT=git HARNESS_STATE_DIR=" + st + " HARNESS_CMD_GO=go",
		"HARNESS_CMD_CURL=curl GITLAB_TOKEN=x",
	}
	for _, set := range sets {
		env := map[string]string{"HARNESS_HOOKS_ENABLE": "all"}
		for _, kv := range strings.Fields(set) {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		for _, hk := range registry.Hooks() {
			for _, pn := range h.fx.PayloadNames() {
				o := h.dispatch(hk, h.fx.Payloads()[pn], env)
				if (o.Exit != 0 && o.Exit != 2) || o.Panic != nil {
					t.Errorf("FAIL[D] [%s] %s × %s：exit=%d panic=%v err=%.160s", set, hk.Name, pn, o.Exit, o.Panic, o.Stderr)
				}
			}
		}
	}
	if e := h.log.Entries(); len(e) > 0 {
		t.Errorf("FAIL[D] 部分配置下发生了外发：%v", e)
	}
}

// configFree 是「开关开了、其他什么都没配」时**允许**出声的钩子 → 允许的输出形态（"deny" / "exit2"）与载荷名。
// 判据只看载荷本身、不依赖任何团队配置的钩子才能进这份名单；新增一项要写明为什么免配置也该出声。
var configFree = map[string]map[string]string{
	// 判据是「push 之后没核实就宣称完成」：只看载荷里的 git push，本身就是通用判据
	"effect-verify-guard": {"post-bash-push-main": "exit2", "post-bash-push-bare": "exit2"},
}

// A3：HARNESS_HOOKS_ENABLE=all + 空配置。
func TestEnabledButUnconfigured(t *testing.T) {
	h := newHarness(t)
	env := map[string]string{"HARNESS_HOOKS_ENABLE": "all"}
	fired := map[string]bool{}
	for _, hk := range registry.Hooks() {
		for _, pn := range h.fx.PayloadNames() {
			if a3Outcome(t, hk.Name, pn, h.dispatch(hk, h.fx.Payloads()[pn], env)) {
				fired[hk.Name+"/"+pn] = true
			}
		}
	}
	// @positive-control: 名单里登记的每一项都必须真的出声——不出声说明名单过期或 A3 没真把钩子打开
	for name, m := range configFree {
		for pn := range m {
			if !fired[name+"/"+pn] {
				t.Errorf("FAIL[A3] 免配置名单里的 %s × %s 没有出声（名单过期？）", name, pn)
			}
		}
	}
	if e := h.log.Entries(); len(e) > 0 {
		t.Errorf("FAIL[A3] 空配置时发生了外发：%v", e)
	}
}

// a3Outcome 判一次空配置运行的输出：静默 → false；出声且在免配置名单里 → true；其余记失败。
func a3Outcome(t *testing.T, name, pn string, o hookrun.Outcome) bool {
	t.Helper()
	if o.Panic != nil {
		t.Errorf("FAIL[A3] %s × %s panic：%v", name, pn, o.Panic)
		return false
	}
	if o.Exit == 0 && len(o.Stdout)+len(o.Stderr) == 0 {
		return false
	}
	if kind := outcomeKind(o); configFree[name][pn] != kind {
		t.Errorf("FAIL[A3] %s × %s 在空配置下出声（%s）且不在免配置名单：exit=%d out=%.160s err=%.160s",
			name, pn, kind, o.Exit, o.Stdout, o.Stderr)
		return false
	}
	return true
}

func outcomeKind(o hookrun.Outcome) string {
	switch {
	case o.Exit == 2:
		return "exit2"
	case strings.Contains(string(o.Stdout), `"deny"`):
		return "deny"
	default:
		return "other"
	}
}
