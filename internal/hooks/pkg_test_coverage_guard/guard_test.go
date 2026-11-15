package pkg_test_coverage_guard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/commitgate"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// testPat 是测试注入的测试命令形态。
const testPat = `(?:^|[\n;&|(]\s*)(?:\w+=\S+\s+)*go\s+test\b`

// 用例表。
func TestCoverage(t *testing.T) {
	const r = "/repo"
	p := r + "/app/internal/models"
	cases := []struct {
		name  string
		cmd   string
		dir   string
		mtime float64
		want  bool
	}{
		{"整包跑 → 覆盖", "go test ./app/internal/models", p, 100, true},
		// @positive-control: 「带 -run 过滤」必然判未覆盖（要拦）；判成覆盖只可能是本门坏了。
		{"带 -run 过滤 → 不覆盖", "go test ./app/internal/models -run TestNewRule", p, 100, false},
		{"-run=. 显式全跑 → 覆盖", "go test -run=. ./app/internal/models", p, 100, true},
		{"./... 递归 → 覆盖子包", "go test ./...", p, 100, true},
		{"上层 /... 递归 → 覆盖", "go test ./app/...", p, 100, true},
		{"跑的是别的包 → 不覆盖", "go test ./app/internal/sqlx", p, 100, false},
		{"跑完又改了（run.ts < mtime）→ 不覆盖", "go test ./...", p, 999, false},
		{"命令里只是提到 go test → 不算跑过", `echo "记得 go test ./..."`, p, 100, false},
		{"前缀相同但不是父目录 → 不覆盖", "go test ./app/internal/model/...", p, 100, false},
		{"一条命令两段，其中一段整包 → 覆盖", "go build ./... && go test ./app/internal/models", p, 100, true},
		{"两段都带过滤 → 不覆盖", "go test ./a -run X && go test ./app/internal/models -run Y", p, 100, false},
		{"带 gcflags（mockey 场景）仍能认出包参数", `go test -gcflags="all=-N -l" ./app/internal/models`, p, 100, true},
		{"环境变量前缀 → 仍算执行", "CGO_ENABLED=1 go test ./...", p, 100, true},
		{"裸导入路径 → 认（GOPATH 布局的仓只能这么跑）", "go test example/foo/bar", r + "/src/example/foo/bar", 100, true},
		{"裸导入路径 + /... 递归 → 认", `go test -gcflags="all=-N -l" example/...`, r + "/src/example/foo/bar", 100, true},
		{"裸导入路径带 -run 过滤 → 仍不算数", "go test example/foo/bar -run TestX", r + "/src/example/foo/bar", 100, false},
		{"-timeout 10m 这类不含斜杠的旗标值 → 不会被当成包", "go test -timeout 10m ./a", r + "/10m", 100, false},
		// ── 补充边界 ──
		{"不给包参数 → 默认当前目录", "go test", r, 100, true},
		{"-run='.*' 带引号也算全跑", "go test -run='.*' ./app/internal/models", p, 100, true},
	}
	spec := Spec(regexp.MustCompile(testPat))
	for _, tc := range cases {
		var runs []commitgate.Coverage
		for _, cv := range commitgate.CoverageOf(spec, tc.cmd, r) {
			cv.TS = 500
			runs = append(runs, cv)
		}
		if got := commitgate.IsCovered(tc.dir, tc.mtime, runs); got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestReason(t *testing.T) {
	m := Reason("/r", "go", []string{"src/example/a", "pkg"}, true)
	if !strings.Contains(m, "cd /r && go test example/a ./pkg") || !strings.Contains(m, "本会话是跑过 go test 的") {
		t.Fatalf("文案不符：\n%s", m)
	}
	if !strings.Contains(Reason("/r", "go", []string{"."}, false), "本会话没有记录到任何 go test 运行。") {
		t.Fatal("没跑过时文案不符")
	}
}

type fakeRunner struct{ goOK bool }

func (f fakeRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Path == "fake-go" {
		if f.goOK {
			return sysexec.Result{}, nil
		}
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Code: 1}
	}
	return sysexec.OS{}.Run(ctx, c)
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("本机没有 git")
	}
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	f := filepath.Join(repo, "pkg", "a.go")
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(f, []byte("package pkg\n"), 0o600)
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "base")
	_ = os.WriteFile(f, []byte("package pkg\n\nvar X = 1\n"), 0o600)
	past := time.Now().Add(-time.Hour)
	_ = os.Chtimes(f, past, past)
	state := t.TempDir()
	cfg := func(goOK bool, goCmd string) *config.Config {
		return config.Load(config.Options{Env: map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent",
			"HARNESS_TEST_COMMAND_PATTERN": testPat, "HARNESS_STATE_DIR": state, "HARNESS_CMD_GIT": "git", "HARNESS_CMD_GO": goCmd},
			Runner: fakeRunner{goOK: goOK}})
	}
	call := func(c *config.Config, event, command string) hookio.Result {
		return run(context.Background(), &hookio.Payload{SessionID: "s", ToolName: "Bash", HookEventName: event, Cwd: repo,
			ToolInput: map[string]any{"command": command}}, c)
	}
	c := cfg(true, "fake-go")
	first := call(c, "PreToolUse", "git commit -m x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"没跑测试就 commit → deny", first.Kind == hookio.KindDeny && strings.Contains(first.Message, "./pkg") && strings.Contains(first.Message, "本会话没有记录到")},
		{"SKIP 放行", call(c, "PreToolUse", "SKIP_PKG_TEST_GUARD=1 git commit -m x").IsPass()},
		{"go 不可执行 → 提示不拦", call(cfg(false, "fake-go"), "PreToolUse", "git commit -m x").Kind == hookio.KindNote},
		{"没配 go → 静默放行", call(cfg(true, ""), "PreToolUse", "git commit -m x").IsPass()},
		{"带 -run 的运行记了也不算", call(c, "PostToolUse", "go test ./pkg -run TestX").IsPass() &&
			call(c, "PreToolUse", "git commit -m x").Kind == hookio.KindDeny},
		{"整包跑过之后 → 放行", call(c, "PostToolUse", "go test ./...").IsPass() && call(c, "PreToolUse", "git commit -m x").IsPass()},
		{"不是 commit → 不动作", call(cfg(true, "fake-go"), "PreToolUse", "git status").IsPass()},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("端到端：%s 不成立（首条 %+v）", ck.name, first)
		}
	}
}
