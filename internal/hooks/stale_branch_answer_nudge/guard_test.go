package stale_branch_answer_nudge

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 判据表（示例配置：excludeRepoPattern=^team-）。
func TestRepoOfPath(t *testing.T) {
	code := "/tmp/harness-selftest-code"
	m := Matcher{Code: code, Biz: anyRe, NonBiz: regexp.MustCompile(`^team-`)}
	cases := []struct{ name, p, want string }{
		// @positive-control: codeRoot 下的业务仓路径必然认得出；认不出只可能是本门坏了
		{"业务仓路径能认出来", code + "/service-a/internal/a.go", "service-a"},
		{"自建仓不算", code + "/team-rules/docs/x.md", ""},
		{"仓外路径不算", "/tmp/x.go", ""},
		{"另一个业务仓也算", code + "/service-b/internal/x.go", "service-b"},
		// 补：边界
		{"Bash 命令里的裸路径也认", "cat " + code + "/service-c/a.go | head", "service-c"},
		{"仓根本身（无尾随路径）不算", code + "/service-a", ""},
	}
	for _, tc := range cases {
		if got := m.RepoOfPath(tc.p); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
	if (Matcher{Biz: anyRe}).RepoOfPath(code+"/service-a/a.go") != "" {
		t.Error("没配 codeRoot → 不认任何仓")
	}
	if (Matcher{Code: "/a/(b", Biz: anyRe}).RepoOfPath("/a/(b/x/y") != "x" {
		t.Error("codeRoot 含正则元字符：按字面路径认")
	}
	if (Matcher{Code: "/a.b", Biz: anyRe}).RepoOfPath("/aXb/x/y") != "" {
		t.Error("codeRoot 里的 . 不许当任意字符")
	}
}

func TestExplicitRef(t *testing.T) {
	re := config.Load(config.Options{Env: map[string]string{}}).MainRefShowRe()
	cases := []struct {
		name, cmd string
		want      bool
	}{
		{"git show origin/master: 算明确 ref", "git -C ~/src/svc-foo show origin/master:a.go", true},
		{"普通 cat 不算", "cat ~/src/svc-foo/a.go", false},
		{"git log 不算", "git -C ~/src/svc-foo log --oneline -3", false},
	}
	for _, tc := range cases {
		if got := re.MatchString(tc.cmd); got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

type rig struct {
	root string
	fx   *testkit.Fixture
	cfg  *config.Config
	log  *testkit.NetLog
}

func newRig(t *testing.T) *rig {
	fx := testkit.NewFixture(t)
	root, _ := filepath.EvalSymlinks(fx.Root)
	log := &testkit.NetLog{}
	c := config.Load(config.Options{Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf,
		"HARNESS_HOOKS_ENABLE": Name, "HARNESS_STATE_DIR": filepath.Join(fx.Root, "state"), "HARNESS_CMD_GIT": "git",
		"HARNESS_CODE_ROOT": root}, Home: fx.Home,
		Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: log, Who: Name, Env: fx.GitEnv}})
	return &rig{root: root, fx: fx, cfg: c, log: log}
}

func (r *rig) send(sid string, ev map[string]any) hookrun.Outcome {
	h, _ := registry.LookupHook(Name)
	ev["session_id"] = sid
	b, _ := json.Marshal(ev)
	return hookrun.Dispatch(context.Background(), h, bytes.NewReader(b), r.cfg)
}

func (r *rig) read(sid string) hookrun.Outcome {
	return r.send(sid, map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Read",
		"tool_input": map[string]any{"file_path": filepath.Join(r.root, "repo", "internal", "x", "x.go")}})
}

func (r *rig) bash(sid, cmd string) hookrun.Outcome {
	return r.send(sid, map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": cmd}})
}

func (r *rig) stop(sid string) hookrun.Outcome {
	return r.send(sid, map[string]any{"hook_event_name": "Stop"})
}

// 端到端：钉住 Stop 判定真能用。
func TestStopEndToEnd(t *testing.T) {
	r := newRig(t)
	sMain := r.read("main")
	oMain := r.stop("main") // 工作区在主干上 → 不吵
	r.fx.Git(t, "checkout", "-q", "-b", "feat/x")
	r.read("s1")
	// @positive-control: 读了停在 feat/x 的业务仓工作区、没按 ref 读 → Stop 必然提醒
	o1 := r.stop("s1")
	o2 := r.stop("s1")
	r.read("s2")
	r.bash("s2", "git -C "+r.fx.Repo+" show origin/main:go.mod")
	o3 := r.stop("s2")
	o4 := r.stop("s3") // 没读过业务仓
	checks := []struct {
		name string
		ok   bool
	}{
		{"PostToolUse 记账零输出", len(sMain.Stdout)+len(sMain.Stderr) == 0 && sMain.Exit == 0},
		{"在主干上 → 不吵", oMain.Exit == 0 && len(oMain.Stderr) == 0},
		{"非主干 → exit 2 提醒", o1.Exit == 2 && strings.Contains(string(o1.Stderr), "repo@feat/x")},
		{"一个会话最多一次", o2.Exit == 0 && len(o2.Stderr) == 0},
		{"用过 git show origin/main: → 不吵", o3.Exit == 0},
		{"没读过业务仓 → 不吵", o4.Exit == 0},
		{"零外发", len(r.log.Entries()) == 0},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s（o1=%s）", c.name, o1.Stderr)
		}
	}
}

func TestFailOpenNoStateDir(t *testing.T) {
	fx := testkit.NewFixture(t)
	c := config.Load(config.Options{Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf,
		"HARNESS_HOOKS_ENABLE": Name, "HARNESS_CODE_ROOT": fx.Root, "HARNESS_CMD_GIT": "git"}, Home: fx.Home})
	h, _ := registry.LookupHook(Name)
	b, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "s"})
	if o := hookrun.Dispatch(context.Background(), h, bytes.NewReader(b), c); o.Exit != 0 || len(o.Stderr) != 0 {
		t.Errorf("没配 stateDir → 放行，实得 %+v", o)
	}
}
