package git_branch_guard

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

type env struct {
	t    *testing.T
	fx   *testkit.Fixture
	real string
	cfg  *config.Config
	log  *testkit.NetLog
}

func newEnv(t *testing.T, extra map[string]string) *env {
	fx := testkit.NewFixture(t)
	real, err := filepath.EvalSymlinks(fx.Repo)
	if err != nil {
		t.Fatal(err)
	}
	e := map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf, "HARNESS_HOOKS_ENABLE": Name,
		"HARNESS_STATE_DIR": filepath.Join(fx.Root, "state"), "HARNESS_CMD_GIT": "git"}
	for k, v := range extra {
		e[k] = v
	}
	log := &testkit.NetLog{}
	c := config.Load(config.Options{Env: e, Home: fx.Home,
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: log, Who: Name, Env: fx.GitEnv},
		Transport: &testkit.TrapTransport{Log: log, Who: Name}})
	return &env{t: t, fx: fx, real: real, cfg: c, log: log}
}

func (e *env) dispatch(ev map[string]any) hookrun.Outcome {
	h, _ := registry.LookupHook(Name)
	b, _ := json.Marshal(ev)
	return hookrun.Dispatch(context.Background(), h, bytes.NewReader(b), e.cfg)
}

func (e *env) edit(sid string) hookrun.Outcome {
	return e.dispatch(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Edit", "session_id": sid,
		"tool_input": map[string]any{"file_path": filepath.Join(e.real, "go.mod")}})
}

func (e *env) commit(sid, cmd string) hookrun.Outcome {
	return e.dispatch(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "session_id": sid,
		"cwd": e.real, "tool_input": map[string]any{"command": cmd}})
}

func denied(o hookrun.Outcome) bool {
	return bytes.Contains(o.Stdout, []byte(`"permissionDecision":"deny"`))
}

// 端到端（临时 git 仓 + 临时状态目录）。
func TestEndToEnd(t *testing.T) {
	e := newEnv(t, nil)
	e.fx.Git(t, "switch", "-qc", "feat/a")
	e.edit("s1")
	r1 := e.commit("s1", "git commit -qm x")
	e.fx.Git(t, "switch", "-qc", "feat/b")
	// @positive-control: 改文件时在 feat/a、commit 时 HEAD 被切到 feat/b —— 「分支被切走必拦」必然命中，它不拦只可能是本门坏了
	r2 := e.commit("s1", "git commit -qm x")
	r3 := e.commit("s1", "git commit -qm x")
	r4 := e.commit("s2", "git commit -qm x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"分支没变 → 不该拦", !denied(r1)},
		{"🔴 分支被切走 → 必须拦（阳性对照不命中 = 门坏了）", denied(r2) && strings.Contains(string(r2.Stdout), "feat/a")},
		{"拦过一次后原样重跑 → 应放行", !denied(r3)},
		{"本会话没改过文件 → 不该拦", !denied(r4)},
		{"零外发", len(e.log.Entries()) == 0},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s（r2=%s）", c.name, r2.Stdout)
		}
	}
}

func TestReposFromCommand(t *testing.T) {
	got := ReposFromCommand("/h", `cd ~/x && git -C "/a b" commit -m y`, "/cwd")
	want := []string{"/a b", "/h/x", "/cwd"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("仓定位不对：%q", got)
	}
	if got := ReposFromCommand("/h", "git commit", ""); len(got) != 0 {
		t.Errorf("无 -C / cd / cwd → 空，实得 %q", got)
	}
}

func TestUntrackedAndShared(t *testing.T) {
	e := newEnv(t, map[string]string{"HARNESS_SHARED_REPOS": "repo"})
	e.edit("s1")
	if err := os.WriteFile(filepath.Join(e.real, "new.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r1 := e.commit("s1", "git commit -qm x")
	r2 := e.commit("s1", "git commit -qm x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"共用仓主工作区 → 拦一次", denied(r1) && strings.Contains(string(r1.Stdout), "共用仓的主工作区")},
		{"原样重跑 → 放行，并提醒未跟踪新文件", !denied(r2) && strings.Contains(string(r2.Stdout), "systemMessage") &&
			strings.Contains(string(r2.Stdout), "new.txt")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：r1=%s r2=%s", c.name, r1.Stdout, r2.Stdout)
		}
	}
}

func TestFailOpen(t *testing.T) {
	e := newEnv(t, map[string]string{"HARNESS_CMD_GIT": "", "HARNESS_STATE_DIR": ""})
	e.edit("s1")
	if o := e.commit("s1", "git commit -m x"); len(o.Stdout)+len(o.Stderr) != 0 || o.Exit != 0 {
		t.Errorf("没配 git / stateDir → 零输出，实得 %+v", o)
	}
	e2 := newEnv(t, nil)
	if o := e2.edit("s1"); len(o.Stdout)+len(o.Stderr) != 0 {
		t.Errorf("PostToolUse 记账不输出，实得 %+v", o)
	}
	if o := e2.commit("s1", "echo commit"); denied(o) {
		t.Error("不是 git commit → 放行")
	}
	nonRepo := e2.dispatch(map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Write", "session_id": "s3",
		"tool_input": map[string]any{"file_path": filepath.Join(e2.fx.Root, "x.txt")}})
	if len(nonRepo.Stdout)+len(nonRepo.Stderr) != 0 {
		t.Error("仓外文件 → 零输出")
	}
}
