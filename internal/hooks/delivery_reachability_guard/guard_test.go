package delivery_reachability_guard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 测试注入的「钩子 / CI 门」路径约定（生产默认为空 = 不回扫）。
var (
	testHookFileRe = regexp.MustCompile(`/guards/[^/]+\.hook$`)
	testCIGateRe   = regexp.MustCompile(`/gates/[^/]+\.gate$`)
)

func noop() Deps {
	return Deps{
		ReadFile: func(string) string { return "" }, Settings: map[string]any{"hooks": map[string]any{}},
		MRStateOf: func(string) *MRState { return nil }, ExistsOnMain: func(string) bool { return true },
		CIMentions: func(string) bool { return true }, HookFileRe: testHookFileRe, CIGateRe: testCIGateRe,
	}
}

func settingsJSON(t *testing.T, s string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// 判定用例 + 边界。
func TestVerdict(t *testing.T) {
	src := func(s string) func(string) string { return func(string) string { return s } }
	mr := func(st *MRState) func(string) *MRState { return func(string) *MRState { return st } }
	cases := []struct {
		name    string
		touched []string
		pushed  []string
		mod     func(*Deps)
		want    bool
	}{
		// @positive-control: 下面「声明了但没注册」这条必然命中，判成不报就是本门自己坏了，别信它的静默。
		{"钩子声明了 @register 但 settings 没注册 → 报", []string{"/x/guards/foo.hook"}, nil,
			func(d *Deps) { d.ReadFile = src("// @register PreToolUse:Bash PostToolUse:Bash\n") }, true},
		{"钩子已注册 → 不报", []string{"/x/guards/foo.hook"}, nil, func(d *Deps) {
			d.ReadFile = src("// @register PreToolUse:Bash\n")
			d.Settings = settingsJSON(t, `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"run-hook $HARNESS_HOME/guards/foo.hook"}]}]}}`)
		}, false},
		{"🔴 matcher 不一致也要算没注册", []string{"/x/guards/foo.hook"}, nil, func(d *Deps) {
			d.ReadFile = src("// @register PreToolUse:Bash\n")
			d.Settings = settingsJSON(t, `{"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"command":"run-hook $HARNESS_HOME/guards/foo.hook"}]}]}}`)
		}, true},
		{"CI 门没挂进任何 job → 报", []string{"/x/gates/newgate.gate"}, nil, func(d *Deps) { d.CIMentions = func(string) bool { return false } }, true},
		{"CI 门挂了 → 不报", []string{"/x/gates/newgate.gate"}, nil, func(*Deps) {}, false},
		{"memory 指针指向 main 上没有的正文 → 报", []string{"/m/memory/rule.md"}, nil, func(d *Deps) {
			d.ReadFile = src("规则正文在 `docs/process/dev-flow.md` §②\n")
			d.ExistsOnMain = func(string) bool { return false }
		}, true},
		{"memory 指针指向的正文在 main 上 → 不报", []string{"/m/memory/rule.md"}, nil,
			func(d *Deps) { d.ReadFile = src("规则正文在 `docs/process/dev-flow.md` §②\n") }, false},
		{"规则仓分支推了但 MR 还 opened → 报", nil, []string{"feat/x"},
			func(d *Deps) { d.MRStateOf = mr(&MRState{State: "opened", IID: 1, Repo: "standards", RuleRepo: true}) }, true},
		{"MR 已 merged → 不报", nil, []string{"feat/x"},
			func(d *Deps) { d.MRStateOf = mr(&MRState{State: "merged", IID: 1, Repo: "standards", RuleRepo: true}) }, false},
		{"🔴 非规则仓的分支（业务仓）→ 不报（本门只管规则/知识的可达性）", nil, []string{"feature/x"},
			func(d *Deps) { d.MRStateOf = mr(&MRState{State: "opened", IID: 2, Repo: "service-a", RuleRepo: false}) }, false},
		{"什么都没写 → 不报", nil, nil, func(*Deps) {}, false},
		{"没配钩子 / CI 门路径约定（默认空）→ ①② 不跑", []string{"/x/guards/foo.hook", "/x/gates/newgate.gate"}, nil, func(d *Deps) {
			d.ReadFile = src("// @register Stop\n")
			d.CIMentions = func(string) bool { return false }
			d.HookFileRe, d.CIGateRe = nil, nil
		}, false},
		// 补充边界
		{"没配 settings → 判据 ① 不跑", []string{"/x/guards/foo.hook"}, nil,
			func(d *Deps) { d.ReadFile = src("// @register Stop\n"); d.Settings = nil }, false},
		{"README 不算钩子", []string{"/x/guards/README.hook"}, nil, func(d *Deps) { d.ReadFile = src("// @register Stop\n") }, false},
		{"没有 @register → 不报", []string{"/x/guards/foo.hook"}, nil, func(d *Deps) { d.ReadFile = src("// nothing\n") }, false},
		{"MEMORY.md 索引不算指针", []string{"/m/memory/MEMORY.md"}, nil, func(d *Deps) {
			d.ReadFile = src("详见 `docs/a/b.md`\n")
			d.ExistsOnMain = func(string) bool { return false }
		}, false},
	}
	for _, tc := range cases {
		d := noop()
		tc.mod(&d)
		got := Verdict(tc.touched, tc.pushed, d)
		if (len(got) > 0) != tc.want {
			t.Errorf("%s：期望报=%v，实得 %d 条 %v", tc.name, tc.want, len(got), got)
		}
	}
}

func asst(parts ...map[string]any) string {
	arr := make([]any, len(parts))
	for i, p := range parts {
		arr[i] = p
	}
	b, _ := json.Marshal(map[string]any{"message": map[string]any{"role": "assistant", "content": arr}})
	return string(b)
}

func text(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func bash(c string) map[string]any {
	return map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": c}}
}

func TestDisclosureAndExtract(t *testing.T) {
	if !AlreadyDisclosed([]string{asst(text("这个 MR 还**未合**，等你点"))}, defDisclosureRe) {
		t.Error("已如实交代「未合」应识别为已披露")
	}
	if AlreadyDisclosed([]string{asst(text("都做完了"))}, defDisclosureRe) {
		t.Error("没交代却判成已披露")
	}
	got := ExtractPushedBranches([]string{asst(bash("git push -o merge_request.create origin feat/x 2>&1 | tail -1")),
		asst(bash("git push origin --delete old")), asst(bash(`echo "git push origin y"`)), asst(bash("git push"))})
	if strings.Join(got, ",") != "feat/x" {
		t.Errorf("push 解析：期望 [feat/x] 实得 %v", got)
	}
	w := func(n, p string) map[string]any {
		return map[string]any{"type": "tool_use", "name": n, "input": map[string]any{"file_path": p}}
	}
	touched := ExtractTouched([]string{asst(w("Write", "/a"), w("Edit", "/b"), w("Read", "/c"), w("Edit", "/a")), "  {bad", "not json"})
	if strings.Join(touched, ",") != "/a,/b" {
		t.Errorf("写过的文件：期望 /a,/b 实得 %v", touched)
	}
	// 只看最近 40 条 assistant 消息：更早的「未合」不算交代
	lines := []string{asst(text("未合"))}
	for i := 0; i < 40; i++ {
		lines = append(lines, asst(text("x")))
	}
	if AlreadyDisclosed(lines, defDisclosureRe) {
		t.Error("超出 40 条窗口的交代不该算")
	}
}

// fakeGL 回 MR 列表并记下请求。
type fakeGL struct {
	calls []string
	body  string
}

func (f *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls = append(f.calls, r.URL.String())
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.body)), Header: http.Header{}, Request: r}, nil
}

func writeTranscript(t *testing.T, path string, lines ...string) {
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 端到端：规则仓（夹具仓）上推过 feat/x，MR 还 opened → stderr 提醒、exit 0；交代过 → 不吵。
func TestEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/team/standards.git")
	tp := filepath.Join(fx.Root, "t.jsonl")
	gl := &fakeGL{body: `[{"state":"opened","iid":12}]`}
	cfg := func() *config.Config {
		return config.Load(config.Options{
			Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.GitLabConf, "HARNESS_CMD_GIT": "git",
				"GITLAB_TOKEN": "x", "HARNESS_RULE_REPOS": fx.Repo},
			Home: fx.Home, Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Who: Name, Env: fx.GitEnv},
			Transport: gl,
		})
	}
	writeTranscript(t, tp, asst(bash("git push origin feat/x")))
	r := run(context.Background(), &hookio.Payload{HookEventName: "Stop", TranscriptPath: tp}, cfg())
	checks := []struct {
		name string
		ok   bool
	}{
		{"只提醒不拦（stderr + exit 0）", r.Kind == hookio.KindNote},
		{"点名 MR 状态", strings.Contains(r.Message, "⏳ repo 的 feat/x 改了规则/知识，MR !12 还是 **opened**")},
		{"按分支查最新一条 MR", len(gl.calls) == 1 && strings.HasSuffix(gl.calls[0],
			"/projects/team%2Fstandards/merge_requests?source_branch=feat%2Fx&order_by=updated_at&sort=desc&per_page=1")},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%+v calls=%v", ck.name, r, gl.calls)
		}
	}
	writeTranscript(t, tp, asst(bash("git push origin feat/x")), asst(text("MR 还待合，等你点")))
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop", TranscriptPath: tp}, cfg()); !r.IsPass() {
		t.Errorf("交代过应不吵：%+v", r)
	}
	gl.body = `[{"state":"merged","iid":12}]`
	writeTranscript(t, tp, asst(bash("git push origin feat/x")))
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop", TranscriptPath: tp}, cfg()); !r.IsPass() {
		t.Errorf("已合应不吵：%+v", r)
	}
}

func TestRuntimeDepsDefaults(t *testing.T) {
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_CONFIG": "/nonexistent"}})
	d := runtimeDeps(context.Background(), c, func(string) {})
	checks := []struct {
		name string
		ok   bool
	}{
		{"没配 settingsPath → nil", d.Settings == nil},
		{"没配 CI 仓 → 判不了不报", d.CIMentions("x.gate")},
		{"没配规则仓 → 判不了不报", d.ExistsOnMain("a/b.md")},
		{"没配 git → MR 不查", d.MRStateOf("feat/x") == nil},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Error(ck.name)
		}
	}
	dir := t.TempDir()
	ci := filepath.Join(dir, ".gitlab-ci.yml")
	if err := os.WriteFile(ci, []byte("script: run-gate gates/gate.gate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ciMentions(dir, []string{".gitlab-ci.yml"}, "gate.gate") || ciMentions(dir, []string{".gitlab-ci.yml"}, "other.gate") {
		t.Error("CI 挂载判定不对")
	}
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop"}, c); !r.IsPass() {
		t.Errorf("没有 transcript 应放行：%+v", r)
	}
}
