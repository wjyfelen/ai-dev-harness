package mr_mergeable_nudge

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 分支解析用例。
func TestBranchOf(t *testing.T) {
	cases := []struct{ name, cmd, want string }{
		// @positive-control: 带尾部重定向的 push 必须解析出分支；解析成 `2>&1` 只可能是门坏了。
		{"尾部 2>&1 | tail", "git -C /tmp/r push -q origin HEAD:refs/heads/fix/a 2>&1 | tail -1", "fix/a"},
		{"重定向后还跟了 echo", "git push -q origin HEAD:refs/heads/chore/b 2>&1 | tail -2; echo done", "chore/b"},
		{"--force-with-lease 里带冒号和 refs/heads/",
			"git push --force-with-lease=refs/heads/b:abc123 origin HEAD:refs/heads/chore/fix-x 2>&1 | tail -6", "chore/fix-x"},
		{"-u 简单形式 + 重定向", "git push -q -u origin fix/a 2>&1 | tail -3", "fix/a"},
		{"重定向到文件也要砍", "git push origin feat/r > /tmp/o.txt 2>&1", "feat/r"},
		{"显式 refspec", "git push -q origin refs/heads/feat/x:refs/heads/feat/x", "feat/x"},
		{"简单形式", "git push origin feat/y", "feat/y"},
		{"带 -C", "git -C /repo push origin docs/z", "docs/z"},
		{"HEAD:refs/heads/x", "git push origin HEAD:refs/heads/fix/a", "fix/a"},
		{"推 tag 不算分支", "git push origin -f refs/tags/v1.2.3-x", ""},
		{"命令里只是提到 git push", `echo "记得 git push origin main"`, ""},
		{"只写 remote 不写分支 → 判不出，不猜", "git push origin", ""},
		{"前面有别的命令", "go test ./... && git push origin feat/w", "feat/w"},
		{"git pull 不算", "git pull --ff-only origin main", ""},
		{"-o 取值紧跟 push，不被当分支", "git push -o merge_request.create origin feat/o", "feat/o"},
		// 补充边界
		{"删分支不算", "git push origin --delete feat/x", ""},
		{"只写 HEAD → 判不出", "git push origin HEAD", ""},
	}
	for _, tc := range cases {
		if got := BranchOf(tc.cmd); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
}

func TestPipelineStatusOf(t *testing.T) {
	st := func(s string) *struct {
		Status string `json:"status"`
	} {
		return &struct {
			Status string `json:"status"`
		}{s}
	}
	cases := []struct {
		name string
		mr   MR
		want string
	}{
		{"head_pipeline 红（分支上另有更新的绿流水线也不算）", MR{HeadPipeline: st("failed")}, "failed"},
		{"head_pipeline 绿", MR{HeadPipeline: st("success")}, "success"},
		{"还没有流水线", MR{}, "无"},
		{"head_pipeline 为 null", MR{HeadPipeline: nil}, "无"},
	}
	for _, tc := range cases {
		if got := PipelineStatusOf(tc.mr); got != tc.want {
			t.Errorf("%s：期望 %s 实得 %s", tc.name, tc.want, got)
		}
	}
}

func TestPushDirOf(t *testing.T) {
	home := "/h"
	cases := []struct{ name, cmd, cwd, want string }{
		{"cd 之后推 → 用 cd 的目录", "cd /tmp/core && git push origin feat/x", "/tmp/app", "/tmp/core"},
		{"git -C 优先", "cd /a && git -C /b push origin x", "/w", "/b"},
		{"没有 cd → hook cwd", "git push origin x", "/w", "/w"},
		{"~ 展开", "cd ~/r && git push origin x", "/w", filepath.Join(home, "r")},
		{"子 shell (cd x && push)", "(cd /tmp/a && git push origin x)", "/w", "/tmp/a"},
		{"cd - 回到上一个目录", "cd /a && cd /b && cd - && git push origin x", "/w", "/a"},
		// 补充边界
		{"相对 cd 按 cwd 解析", "cd sub && git push origin x", "/w", "/w/sub"},
		{"带引号的 cd", `cd "/q" && git push origin x`, "/w", "/q"},
	}
	for _, tc := range cases {
		if got := PushDirOf(home, tc.cmd, tc.cwd); got != tc.want {
			t.Errorf("%s：期望 %s 实得 %s", tc.name, tc.want, got)
		}
	}
}

// fakeGL：列表与详情按路径回包。
type fakeGL struct {
	calls  []string
	list   string
	detail string
}

func (f *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL.String()
	f.calls = append(f.calls, u)
	body := f.list
	if strings.Contains(u, "/merge_requests/") {
		body = f.detail
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

type env struct {
	fx    *testkit.Fixture
	state string
	gl    *fakeGL
}

func newEnv(t *testing.T, gl *fakeGL) *env {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "git@gitlab.example.com:team/app.git")
	return &env{fx: fx, state: filepath.Join(fx.Root, "state"), gl: gl}
}

func (e *env) cfg() *config.Config {
	return config.Load(config.Options{
		Env: map[string]string{"HOME": e.fx.Home, "HARNESS_HOOKS_CONFIG": e.fx.GitLabConf, "HARNESS_CMD_GIT": "git",
			"GITLAB_TOKEN": "x", "HARNESS_STATE_DIR": e.state},
		Home:      e.fx.Home,
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Who: Name, Env: e.fx.GitEnv},
		Transport: e.gl,
	})
}

func (e *env) push(cmd string) hookio.Result {
	return run(context.Background(), &hookio.Payload{SessionID: "s", HookEventName: "PostToolUse", ToolName: "Bash",
		Cwd: e.fx.Repo, ToolInput: map[string]any{"command": cmd}}, e.cfg())
}

func (e *env) stop() hookio.Result {
	return run(context.Background(), &hookio.Payload{SessionID: "s", HookEventName: "Stop"}, e.cfg())
}

func TestEndToEnd(t *testing.T) {
	gl := &fakeGL{list: `[{"iid":5}]`,
		detail: `{"iid":5,"has_conflicts":true,"draft":true,"web_url":"W5","head_pipeline":{"status":"running"}}`}
	e := newEnv(t, gl)
	if r := e.push("git push origin feat/x 2>&1 | tail -1"); !r.IsPass() || len(gl.calls) != 0 {
		t.Fatalf("记账阶段应零输出零请求：%+v %v", r, gl.calls)
	}
	r := e.stop()
	checks := []struct {
		name string
		ok   bool
	}{
		{"有冲突 → exit 2", r.Kind == hookio.KindBlock},
		{"点名 MR 与原因", strings.Contains(r.Message, "▸ team/app !5  🔴 有冲突 · ⏳ 流水线还在跑（running） · Draft")},
		{"带 web_url", strings.Contains(r.Message, "W5")},
		{"按记账分支查", len(gl.calls) == 2 && strings.Contains(gl.calls[0], "/projects/team%2Fapp/merge_requests?state=opened&source_branch=feat%2Fx")},
		{"详情按 iid 查", len(gl.calls) == 2 && strings.HasSuffix(gl.calls[1], "/projects/team%2Fapp/merge_requests/5")},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%+v calls=%v", ck.name, r, gl.calls)
		}
	}
	if r := e.stop(); !r.IsPass() {
		t.Errorf("同一批结果只报一次：%+v", r)
	}
}

func TestQuiet(t *testing.T) {
	gl := &fakeGL{list: `[{"iid":5}]`, detail: `{"iid":5,"head_pipeline":{"status":"success"}}`}
	e := newEnv(t, gl)
	e.push("git push origin feat/x")
	if r := e.stop(); !r.IsPass() {
		t.Errorf("绿且无冲突 → 不吵：%+v", r)
	}
	gl2 := &fakeGL{list: `[]`}
	e2 := newEnv(t, gl2)
	e2.push("git push origin feat/x")
	if r := e2.stop(); !r.IsPass() || len(gl2.calls) != 1 {
		t.Errorf("没有 open MR → 不吵：%+v %v", r, gl2.calls)
	}
	// origin 不在 gitlab.url 主机 → 不记账、Stop 零请求，记账那一下留一行说明
	gl3 := &fakeGL{list: `[{"iid":1}]`}
	e3 := newEnv(t, gl3)
	e3.fx.Git(t, "remote", "set-url", "origin", "https://github.com/a/b.git")
	if r := e3.push("git push origin feat/x"); r.Kind != hookio.KindNote {
		t.Errorf("主机不一致应留一行说明：%+v", r)
	}
	if r := e3.stop(); !r.IsPass() || len(gl3.calls) != 0 {
		t.Errorf("没记账 → Stop 零请求：%+v %v", r, gl3.calls)
	}
}

func TestMaxBranchesAndBudget(t *testing.T) {
	gl := &fakeGL{list: `[]`}
	e := newEnv(t, gl)
	for _, b := range []string{"a", "b", "c", "d", "e", "f", "g", "a"} {
		e.push("git push origin " + b)
	}
	var st state
	hookio.LoadJSON(hookio.SessionFile(filepath.Join(e.state, "mr-mergeable"), "s"), &st)
	if len(st.Pushes) != maxBranches || st.Pushes[0].Branch != "c" || st.Pushes[5].Branch != "a" {
		t.Errorf("只留最近 %d 条（a 掉出窗口后重推再记一次）：%+v", maxBranches, st.Pushes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), minLeft/2)
	defer cancel()
	var v any
	if err := api(ctx, nil, "/x", &v); err != errBudget {
		t.Errorf("预算不足应直接放弃：%v", err)
	}
}

func TestDisabledWithoutConfig(t *testing.T) {
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_CONFIG": "/nonexistent"}})
	if r := run(context.Background(), &hookio.Payload{HookEventName: "Stop"}, c); !r.IsPass() {
		t.Errorf("没配 stateDir / GitLab 应放行：%+v", r)
	}
}
