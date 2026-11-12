package pipeline_green_guard

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 纯函数用例表（push 解析的那批在 internal/pushparse，
// gitlab 共用自检在 internal/gitlab）。
func TestMergeVerdict(t *testing.T) {
	cases := []struct {
		name string
		mrs  []MR
		want string
	}{
		// @positive-control: 流水线全绿、但 MR 与主干冲突 —— 必然命中的形状。
		{"has_conflicts=true → conflict", []MR{{IID: 1, HasConflicts: true}}, "conflict"},
		{"detailed_merge_status=conflict → conflict", []MR{{IID: 1, DetailedMergeStatus: "conflict"}}, "conflict"},
		{"merge_status=broken_status → conflict", []MR{{IID: 1, MergeStatus: "broken_status"}}, "conflict"},
		{"mergeable → ok", []MR{{IID: 1, DetailedMergeStatus: "mergeable"}}, "ok"},
		{"checking 不冒充放行", []MR{{IID: 1, DetailedMergeStatus: "checking"}}, "checking"},
		{"没有 open MR → none", nil, "none"},
		{"多个 MR 只要一个冲突就判 conflict", []MR{{IID: 1, DetailedMergeStatus: "mergeable"}, {IID: 2, HasConflicts: true}}, "conflict"},
	}
	for _, tc := range cases {
		if got, _ := MergeVerdict(tc.mrs); got != tc.want {
			t.Errorf("%s：期望 %s 实得 %s", tc.name, tc.want, got)
		}
	}
}

func TestVerdict(t *testing.T) {
	ps := func(st ...string) []Pipeline {
		out := []Pipeline{}
		for _, s := range st {
			out = append(out, Pipeline{Status: s})
		}
		return out
	}
	cases := []struct {
		name string
		in   []Pipeline
		want string
	}{
		{"全绿", ps("success", "success"), "green"},
		// @positive-control: 分支流水线绿、MR 流水线红必须判 red。
		{"一绿一红 → red", ps("success", "failed"), "red"},
		{"running 不算绿", ps("success", "running"), "waiting"},
		{"pending 不算绿", ps("pending"), "waiting"},
		{"skipped 算绿", ps("skipped"), "green"},
		{"红 + 还在跑 → red（红优先）", ps("failed", "running"), "red"},
		{"查不到 → none（不是绿）", ps(), "none"},
		{"取不到数组 → none", nil, "none"},
	}
	for _, tc := range cases {
		if got, _ := Verdict(tc.in); got != tc.want {
			t.Errorf("%s：期望 %s 实得 %s", tc.name, tc.want, got)
		}
	}
}

func TestPushTargets(t *testing.T) {
	home := "/h"
	dirs := func(cmd, cwd string) []string {
		out := []string{}
		for _, x := range PushTargets(home, cmd, cwd) {
			out = append(out, x.Dir)
		}
		return out
	}
	cases := []struct {
		name, cmd, cwd string
		want           []string
	}{
		{"cd 之后 push → 记在 cd 的目录", "cd /tmp/core && git push origin feat/x", "/tmp/app", []string{"/tmp/core"}},
		{"~ 展开", "cd ~/src/r && git push", "/x", []string{"/h/src/r"}},
		{"git -C 优先于 cd", "cd /a && git -C /b push", "/x", []string{"/b"}},
		{"相对 cd 按当前目录解析", "cd sub && git push", "/base", []string{"/base/sub"}},
		{"没有 cd → hook cwd", "git push origin x", "/w", []string{"/w"}},
		{"两段 push 各在各的目录", "cd /a && git push && cd /b && git push", "/x", []string{"/a", "/b"}},
		{"子 shell (cd x && push)", "(cd /tmp/a && git push)", "/w", []string{"/tmp/a"}},
		{"cd - 回到上一个目录", "cd /a && cd /b && cd - && git push", "/w", []string{"/a"}},
		{"echo 提到 push 不算目标", `cd /a && echo "git push"`, "/x", []string{}},
	}
	for _, tc := range cases {
		if got := dirs(tc.cmd, tc.cwd); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestProjectPathOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://gitlab.example.com/team/automation.git": "team/automation",
		"git@gitlab.example.com:group/app.git":           "group/app",
		"https://gitlab.example.com/a/b/c.git":           "a/b/c",
		"https://gitlab.example.com/repo":                "",
	} {
		if got := ProjectPathOf(in); got != want {
			t.Errorf("ProjectPathOf(%q)：期望 %q 实得 %q", in, want, got)
		}
	}
}

// fakeGitLab 按 URL 返回固定回包，并记下请求。
type fakeGitLab struct {
	pipelines, mrs string
	urls           []string
}

func (f *fakeGitLab) RoundTrip(req *http.Request) (*http.Response, error) {
	f.urls = append(f.urls, req.URL.String())
	body := f.mrs
	if strings.Contains(req.URL.Path, "/pipelines") {
		body = f.pipelines
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

// 端到端：真 git 仓（origin 在 gitlab.url 主机上）+ 假 GitLab，走 PostToolUse 记账 → Stop 判定。
func TestRunEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/team/app.git")
	now := time.Unix(1_700_000_000, 0)
	gl := &fakeGitLab{pipelines: `[{"status":"success"},{"status":"failed","web_url":"https://gitlab.example.com/p/1"}]`, mrs: `[]`}
	c := config.Load(config.Options{
		Env: map[string]string{"HARNESS_STATE_DIR": filepath.Join(fx.Root, "st"), "HARNESS_CMD_GIT": "git",
			"HARNESS_HOOKS_CONFIG": fx.GitLabConf, "GITLAB_TOKEN": "tok"},
		Home: fx.Home, Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Env: fx.GitEnv},
		Transport: gl, Now: func() time.Time { return now },
	})
	ctx := context.Background()
	post := &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", SessionID: "s", Cwd: fx.Repo,
		ToolInput: map[string]any{"command": "git push origin main 2>&1 | tail -1"}}
	if r := run(ctx, post, c); !r.IsPass() {
		t.Fatalf("记账侧应零输出，得 %+v", r)
	}
	stop := &hookio.Payload{HookEventName: "Stop", SessionID: "s"}
	r := run(ctx, stop, c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "**流水线是红的**") || !strings.Contains(r.Message, "failed") {
		t.Fatalf("一绿一红应拦收尾，得 %+v", r)
	}
	if len(gl.urls) == 0 || !strings.HasPrefix(gl.urls[0], "https://gitlab.example.com/api/v4/projects/team%2Fapp/pipelines?sha=") {
		t.Fatalf("请求应发往 gitlab.url 且项目路径编码，得 %v", gl.urls)
	}
	run(ctx, stop, c)
	r = run(ctx, stop, c)
	if !strings.Contains(r.Message, "已经拦到上限") {
		t.Fatalf("第 3 次应写明拦到上限，得 %+v", r)
	}
	if r := run(ctx, stop, c); !r.IsPass() {
		t.Fatalf("拦够 3 次后放行，得 %+v", r)
	}
}

func TestRunWaitingAndGreen(t *testing.T) {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "git@gitlab.example.com:team/app.git")
	gl := &fakeGitLab{pipelines: `[]`, mrs: `[{"iid":7,"detailed_merge_status":"checking"}]`}
	now := time.Unix(1_700_000_000, 0)
	c := config.Load(config.Options{
		Env: map[string]string{"HARNESS_STATE_DIR": filepath.Join(fx.Root, "st"), "HARNESS_CMD_GIT": "git",
			"HARNESS_HOOKS_CONFIG": fx.GitLabConf, "GITLAB_TOKEN": "tok"},
		Home: fx.Home, Runner: &testkit.TrapRunner{Log: &testkit.NetLog{}, Env: fx.GitEnv},
		Transport: gl, Now: func() time.Time { return now },
	})
	ctx := context.Background()
	run(ctx, &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", SessionID: "w", Cwd: fx.Repo,
		ToolInput: map[string]any{"command": "git push"}}, c)
	r := run(ctx, &hookio.Payload{HookEventName: "Stop", SessionID: "w"}, c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "还没跑完") || !strings.Contains(r.Message, "!7") {
		t.Fatalf("刚 push 查不到流水线 + MR checking → 等待，得 %+v", r)
	}
	gl.pipelines, gl.mrs = `[{"status":"success"}]`, `[{"iid":7,"detailed_merge_status":"mergeable"}]`
	if r := run(ctx, &hookio.Payload{HookEventName: "Stop", SessionID: "w"}, c); !r.IsPass() {
		t.Fatalf("全绿且可合 → 放行，得 %+v", r)
	}
}

func TestRunFailOpen(t *testing.T) {
	ctx := context.Background()
	stop := &hookio.Payload{HookEventName: "Stop", SessionID: "x"}
	none := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	if r := run(ctx, stop, none); !r.IsPass() {
		t.Fatalf("没配 stateDir → 放行，得 %+v", r)
	}
	dir := t.TempDir()
	if err := hookio.SaveJSON(hookio.SessionFile(filepath.Join(dir, "pipeline-green"), "x"),
		state{Pushes: []push{{Proj: "a/b", Br: "m", Sha: "abc"}}}); err != nil {
		t.Fatal(err)
	}
	noGL := config.Load(config.Options{Env: map[string]string{"HARNESS_STATE_DIR": dir}, Home: dir})
	if r := run(ctx, stop, noGL); !r.IsPass() {
		t.Fatalf("有记账但没配 GitLab → 放行，得 %+v", r)
	}
	tok := config.Load(config.Options{Env: map[string]string{"HARNESS_STATE_DIR": dir,
		"HARNESS_HOOKS_CONFIG": testkit.WriteGitLabConf(t, dir), "GITLAB_TOKEN": "t"}, Home: dir,
		Transport: &testkit.TrapTransport{Log: &testkit.NetLog{}}})
	if r := run(ctx, stop, tok); r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "查不到") {
		t.Fatalf("API 报错 → 查不到 ≠ 绿，应拦，得 %+v", r)
	}
}

// push 到命令里写明的远端（fork）时，记账用的是那个远端，不是配置的 origin。
func TestRecordUsesPushedRemote(t *testing.T) {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/team/app.git")
	fx.Git(t, "remote", "add", "fork", "https://gitlab.example.com/me/app.git")
	gl := &fakeGitLab{pipelines: `[{"status":"failed"}]`, mrs: `[]`}
	c := config.Load(config.Options{
		Env: map[string]string{"HARNESS_STATE_DIR": filepath.Join(fx.Root, "st"), "HARNESS_CMD_GIT": "git",
			"HARNESS_HOOKS_CONFIG": fx.GitLabConf, "GITLAB_TOKEN": "tok"},
		Home: fx.Home, Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Env: fx.GitEnv},
		Transport: gl, Now: func() time.Time { return time.Unix(1_700_000_000, 0) },
	})
	ctx := context.Background()
	post := &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", SessionID: "s", Cwd: fx.Repo,
		ToolInput: map[string]any{"command": "git push fork main"}}
	run(ctx, post, c)
	run(ctx, &hookio.Payload{HookEventName: "Stop", SessionID: "s"}, c)
	// @positive-control: push 到 fork → 查的必然是 me%2Fapp；查成 team%2Fapp 就是又回到了配置的 origin
	if len(gl.urls) == 0 || !strings.Contains(gl.urls[0], "/projects/me%2Fapp/") {
		t.Fatalf("应按 push 的远端（fork）记账查询，得 %v", gl.urls)
	}
}
