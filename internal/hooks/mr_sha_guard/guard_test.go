package mr_sha_guard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 判定表。
func TestVerdict(t *testing.T) {
	cases := []struct {
		hasOpen, hasDone bool
		ahead            int
		want, why        string
	}{
		{true, false, 0, "open", "MR 开着 → 提醒 sha 变了"},
		{true, true, 3, "open", "open 优先于 stranded"},
		// @positive-control: 「MR已合且还领先主干」必然判搁浅；判不出只可能是判定表坏了
		{false, true, 2, "stranded", "MR 已合 + 还领先主干 → 搁浅"},
		{false, true, 0, "", "MR 已合但都进主干了 → 不吵"},
		{false, false, 5, "", "新分支还没提 MR → 不吵（否则每条新分支都报）"},
		{false, false, 0, "", "什么都没有 → 不吵"},
	}
	for _, tc := range cases {
		if got := Verdict(tc.hasOpen, tc.hasDone, tc.ahead); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.why, tc.want, got)
		}
	}
}

// 目标分支解析（带重定向 / -o 取值的形状）。
func TestTargetBranchOf(t *testing.T) {
	cases := []struct {
		cmd, want string
		kind      int
		why       string
	}{
		{"git push -q origin HEAD:refs/heads/fix/x 2>&1 | tail -1", "fix/x", TargetBranch, "尾部 2>&1 不被当分支"},
		{"git push -o merge_request.create -o merge_request.draft origin feat/x:feat/x", "feat/x", TargetBranch, "-o 的值不被当分支"},
		{"git -C /tmp/r push origin HEAD:feat/y >/dev/null 2>&1", "feat/y", TargetBranch, "HEAD:dst 取右半边 + 重定向"},
		{"git push origin feat/z", "feat/z", TargetBranch, "普通 push"},
		{"git push", "", TargetCurrent, "裸 push → 当前分支"},
		{"git push -u origin", "", TargetCurrent, "只给 remote → 当前分支"},
		{"git push origin --delete feat/x", "", TargetSkip, "删分支不判"},
		{`echo "git push origin x" && ls`, "", TargetCurrent, "只是提到 push → 没有 push 段"},
		// 补充边界
		{"git push origin HEAD", "", TargetCurrent, "只写 HEAD → 当前分支"},
		{"git push origin v1 --tags", "", TargetSkip, "推 tag 不判"},
		{"git push origin :old", "", TargetSkip, "冒号删远端分支不判"},
	}
	for _, tc := range cases {
		got, kind := TargetBranchOf(tc.cmd)
		if got != tc.want || kind != tc.kind {
			t.Errorf("解析·%s：期望 (%q,%d) 实得 (%q,%d)", tc.why, tc.want, tc.kind, got, kind)
		}
	}
}

// fakeGL 按 state= 回 MR 列表，记下请求 URL。
type fakeGL struct {
	calls []string
	byQ   map[string]string // URL 子串 → JSON
}

func (f *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL.String()
	f.calls = append(f.calls, u)
	for k, v := range f.byQ {
		if strings.Contains(u, k) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(v)), Header: http.Header{}, Request: r}, nil
		}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("[]")), Header: http.Header{}, Request: r}, nil
}

type env struct {
	fx  *testkit.Fixture
	log *testkit.NetLog
}

// newEnv：夹具仓 origin=gitlab.url 主机，在 feat/x 上比 origin/main 多一个 commit。
func newEnv(t *testing.T) *env {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/team/app.git")
	fx.Git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	fx.Git(t, "checkout", "-q", "-b", "feat/x")
	if err := os.WriteFile(filepath.Join(fx.Repo, "n.txt"), []byte("n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.Git(t, "add", "-A")
	fx.Git(t, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "n")
	return &env{fx: fx, log: &testkit.NetLog{}}
}

func (e *env) run(t *testing.T, cmd string, gl *fakeGL) hookio.Result {
	t.Helper()
	c := config.Load(config.Options{
		Env: map[string]string{"HOME": e.fx.Home, "HARNESS_HOOKS_CONFIG": e.fx.GitLabConf, "HARNESS_CMD_GIT": "git",
			"GITLAB_TOKEN": "x"},
		Home:      e.fx.Home,
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: e.log, Who: Name, Env: e.fx.GitEnv},
		Transport: gl,
	})
	p := &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", Cwd: e.fx.Repo,
		ToolInput: map[string]any{"command": cmd}}
	return run(context.Background(), p, c)
}

func TestOpenMR(t *testing.T) {
	e := newEnv(t)
	gl := &fakeGL{byQ: map[string]string{"state=opened": `[{"iid":7,"title":"T","web_url":"https://gitlab.example.com/team/app/-/merge_requests/7"}]`}}
	r := e.run(t, "git push 2>&1 | tail -1", gl)
	head := e.fx.Git(t, "rev-parse", "HEAD")[:8]
	checks := []struct {
		name string
		ok   bool
	}{
		{"open MR → exit 2 提醒", r.Kind == hookio.KindBlock},
		{"点名 MR", strings.Contains(r.Message, "!7 T")},
		{"给出新 sha", strings.Contains(r.Message, "feat/x 上的 MR sha 已变为 "+head)},
		{"按当前分支查，不是 null", len(gl.calls) == 1 && strings.Contains(gl.calls[0], "/projects/team%2Fapp/merge_requests?state=opened&source_branch=feat%2Fx")},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%+v calls=%v", ck.name, r, gl.calls)
		}
	}
}

func TestStranded(t *testing.T) {
	e := newEnv(t)
	gl := &fakeGL{byQ: map[string]string{"state=merged": `[{"iid":3,"state":"merged","title":"M","web_url":"u3"}]`}}
	r := e.run(t, "git push origin feat/x", gl)
	checks := []struct {
		name string
		ok   bool
	}{
		{"已合 + 领先 → exit 2", r.Kind == hookio.KindBlock},
		{"说 1 个 commit 进不了主干", strings.Contains(r.Message, "你刚推的 1 个 commit 进不了主干")},
		{"列出已合 MR", strings.Contains(r.Message, "!3 [merged] M")},
		{"核实命令用 origin/main", strings.Contains(r.Message, "git rev-list --count origin/main..feat/x")},
		{"fetch 被陷阱记账（真会去拉主干）", e.log.Has(Name, "fetch -q origin main")},
		{"查了 opened / merged / closed", len(gl.calls) == 3},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%+v calls=%v net=%v", ck.name, r, gl.calls, e.log.Entries())
		}
	}
}

func TestQuietCases(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		name, cmd string
		calls     int
	}{
		{"新分支还没提 MR → 不吵", "git push origin feat/x", 3},
		{"推主干 → 不查", "git push origin main", 0},
		{"删分支 → 不查", "git push origin --delete feat/x", 0},
		{"只是提到 push → 不查", `echo "git push origin x"`, 0},
	}
	for _, tc := range cases {
		gl := &fakeGL{}
		if r := e.run(t, tc.cmd, gl); !r.IsPass() || len(gl.calls) != tc.calls {
			t.Errorf("%s：%+v calls=%v", tc.name, r, gl.calls)
		}
	}
	// 全在主干里（ahead=0）→ 不查已合 MR
	e.fx.Git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	gl := &fakeGL{byQ: map[string]string{"state=merged": `[{"iid":3}]`}}
	if r := e.run(t, "git push origin feat/x", gl); !r.IsPass() || len(gl.calls) != 1 {
		t.Errorf("已全进主干应不吵且只查 opened：%+v calls=%v", r, gl.calls)
	}
}

func TestForeignOriginZeroRequests(t *testing.T) {
	e := newEnv(t)
	e.fx.Git(t, "remote", "set-url", "origin", "https://github.com/a/b.git")
	gl := &fakeGL{}
	r := e.run(t, "git push origin feat/x", gl)
	if len(gl.calls) != 0 || r.Kind != hookio.KindNote || !strings.Contains(r.Message, "不一致") {
		t.Errorf("origin=github.com 应零请求并留一行说明：%+v calls=%v", r, gl.calls)
	}
}

// 网络失败 = 查不到 open MR，按 B 判据走；全部查不到 → 放行（fail-open）。
func TestNetworkFailOpen(t *testing.T) {
	e := newEnv(t)
	c := config.Load(config.Options{
		Env: map[string]string{"HOME": e.fx.Home, "HARNESS_HOOKS_CONFIG": e.fx.GitLabConf, "HARNESS_CMD_GIT": "git",
			"GITLAB_TOKEN": "x"},
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: e.log, Who: Name, Env: e.fx.GitEnv},
		Transport: rtFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("down") }),
	})
	p := &hookio.Payload{HookEventName: "PostToolUse", Cwd: e.fx.Repo, ToolInput: map[string]any{"command": "git push"}}
	if r := run(context.Background(), p, c); !r.IsPass() {
		t.Errorf("网络失败应放行：%+v", r)
	}
	if r := run(context.Background(), &hookio.Payload{HookEventName: "PreToolUse", ToolInput: map[string]any{"command": "git push"}}, c); !r.IsPass() {
		t.Errorf("非 PostToolUse 应放行：%+v", r)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
