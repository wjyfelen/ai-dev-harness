package go_lint_guard

import (
	"context"
	"errors"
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

// lintPat 是测试注入的 lint 命令形态。
const lintPat = `(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*(?:\S*/)?golangci-lint\s+run\b`

// 用例表。
func TestCoverage(t *testing.T) {
	const r = "/repo"
	p := r + "/src/internal/foo"
	cases := []struct {
		name  string
		cmd   string
		dir   string
		want  bool
		mtime float64
	}{
		{"本目录递归 → 覆盖子目录", "golangci-lint run ./...", r + "/a/b", true, 100},
		{"指定包 → 覆盖", "golangci-lint run ./src/internal/foo", p, true, 100},
		{"跑的是别的包 → 不覆盖", "golangci-lint run ./src/internal/bar", p, false, 100},
		// @positive-control: 「跑完又改了」必然判未覆盖（要拦）；判成覆盖只可能是本门坏了。
		{"跑完又改了（run.ts < mtime）→ 不覆盖", "golangci-lint run ./...", p, false, 999},
		{"命令里只是提到 → 不算跑过", `echo "记得跑 golangci-lint run"`, p, false, 100},
		{"绝对路径调用（装在 ~/go/bin）→ 认", "/home/u/go/bin/golangci-lint run ./...", r + "/x", true, 100},
		{"带 -c 指配置文件 → 配置路径不会被当成包", "golangci-lint run -c /repo/.golangci.yml ./src/internal/foo", p, true, 100},
		{"不给包参数 → 默认当前目录递归", "golangci-lint run", r + "/anything", true, 100},
		{"从子 module 根跑的裸相对路径（GOPATH 布局）", "golangci-lint run -c /repo/.golangci.yml ./internal/foo/...", r + "/internal/foo/sub", true, 100},
		{"前缀相同但不是父目录 → 不覆盖", "golangci-lint run ./src/internal/foox/...", p, false, 100},
		{"一条命令两段，其中一段是 lint → 覆盖", "go build ./... && golangci-lint run ./...", r + "/z", true, 100},
		{"-D 分离式取值不会吃掉包参数", "golangci-lint run -D depguard ./src/internal/foo", p, true, 100},
		// ── 补充边界 ──
		{"环境变量前缀 → 仍算执行", "GOFLAGS=-mod=mod golangci-lint run ./...", r + "/q", true, 100},
		{"裸导入路径记 src/ 候选", "golangci-lint run example/foo", r + "/src/example/foo", true, 100},
	}
	spec := Spec(regexp.MustCompile(lintPat))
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

func TestReasonGopath(t *testing.T) {
	msg := Reason("/r", "golangci-lint", []string{"src/mod/a/b", "src/mod"})
	if !strings.Contains(msg, "cd /r/src/mod && golangci-lint run -c /r/.golangci.yml ./a/b ./") {
		t.Fatalf("GOPATH 布局应 cd 进 module 根，得：\n%s", msg)
	}
	if !strings.Contains(Reason("/r", "gl", []string{"pkg/x"}), "cd /r && gl run -c /r/.golangci.yml ./pkg/x") {
		t.Fatal("常规布局应在仓根跑")
	}
}

// fakeRunner：golangci-lint 由 ok 决定能不能跑，其余命令真跑。
type fakeRunner struct{ ok bool }

func (f fakeRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Path == "fake-lint" {
		if f.ok {
			return sysexec.Result{}, nil
		}
		return sysexec.Result{ExitCode: -1}, errors.New("not found")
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
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(repo, "pkg"), 0o700))
	must(os.WriteFile(filepath.Join(repo, ".golangci.yml"), []byte("run: {}\n"), 0o600))
	must(os.WriteFile(filepath.Join(repo, "pkg", "a.go"), []byte("package pkg\n"), 0o600))
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "base")
	must(os.WriteFile(filepath.Join(repo, "pkg", "a.go"), []byte("package pkg\n\nvar X = 1\n"), 0o600))
	past := time.Now().Add(-time.Hour)
	must(os.Chtimes(filepath.Join(repo, "pkg", "a.go"), past, past))

	state := t.TempDir()
	cfg := func(lintOK bool, lintCmd string) *config.Config {
		env := map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent", "HARNESS_LINT_COMMAND_PATTERN": lintPat,
			"HARNESS_STATE_DIR": state, "HARNESS_CMD_GIT": "git", "HARNESS_CMD_GOLANGCI_LINT": lintCmd}
		return config.Load(config.Options{Env: env, Runner: fakeRunner{ok: lintOK}})
	}
	call := func(c *config.Config, sid, event, command string) hookio.Result {
		return run(context.Background(), &hookio.Payload{SessionID: sid, ToolName: "Bash", HookEventName: event, Cwd: repo,
			ToolInput: map[string]any{"command": command}}, c)
	}
	c := cfg(true, "fake-lint")
	r := call(c, "s1", "PreToolUse", "git commit -m x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"没跑 lint 就 commit → deny", r.Kind == hookio.KindDeny && strings.Contains(r.Message, "      pkg") && strings.Contains(r.Message, "fake-lint run -c")},
		{"SKIP 放行", call(c, "s1", "PreToolUse", "SKIP_GO_LINT_GUARD=1 git commit -m x").IsPass()},
		{"lint 不可执行 → 提示不拦", call(cfg(false, "fake-lint"), "s1", "PreToolUse", "git commit -m x").Kind == hookio.KindNote},
		{"没配 golangci-lint → 静默放行", call(cfg(true, ""), "s1", "PreToolUse", "git commit -m x").IsPass()},
		{"记录侧零输出", call(c, "s1", "PostToolUse", "golangci-lint run ./...").IsPass()},
		{"跑过之后 commit → 放行", call(c, "s1", "PreToolUse", "git -C "+repo+" commit -m x").IsPass()},
		{"别的会话的记录不算", call(c, "s2", "PreToolUse", "git commit -m x").Kind == hookio.KindDeny},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("端到端：%s 不成立（首条结果 %+v）", ck.name, r)
		}
	}
	must(os.Remove(filepath.Join(repo, ".golangci.yml")))
	if !call(c, "s3", "PreToolUse", "git commit -m x").IsPass() {
		t.Error("仓里没有 .golangci.yml 应放行")
	}
}
