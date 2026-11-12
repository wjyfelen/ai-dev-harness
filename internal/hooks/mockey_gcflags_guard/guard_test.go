package mockey_gcflags_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// testPat 是测试注入的测试命令形态。
const testPat = `(?:^|[\n;&|(]\s*)go\s+test\b`

// 用例表。
func TestCommandShape(t *testing.T) {
	re := regexp.MustCompile(testPat)
	cases := []struct {
		cmd  string
		want bool
		why  string
	}{
		{`grep -n "gcflags\|go test" CLAUDE.md`, false, "引号里的 go test 不误判"},
		{`echo 'run go test later'`, false, "单引号内不误判"},
		{`cat f | grep "go test"`, false, "管道+引号不误判"},
		// @positive-control: 「裸跑 go test」是原样场景，必然命中；不命中只可能是本门坏了。
		{`go test ./...`, true, "裸 go test 仍拦"},
		{`cd x && go test ./pkg`, true, "&& 后仍拦"},
		{`make b; go test -v`, true, "; 后仍拦"},
		{`(go test ./...)`, true, "子 shell 仍拦"},
		{`grep go test x`, false, "非命令位置本就不匹配"},
		// ── 补充边界 ──
		{`echo "unterminated; go test ./...`, true, "落单引号原样留着，宁可误报"},
	}
	for _, tc := range cases {
		if got := re.MatchString(StripQuoted(tc.cmd)); got != tc.want {
			t.Errorf("%s | %s：期望 %v 实得 %v", tc.why, tc.cmd, tc.want, got)
		}
	}
	if !gcflagsRe.MatchString(`go test -gcflags="all=-l -N" ./...`) {
		t.Error("-gcflags 识别失效")
	}
}

func TestUsesMockey(t *testing.T) {
	d := t.TempDir()
	sub := filepath.Join(d, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(d, "go.mod"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("module x\n\nrequire github.com/bytedance/mockey v1.2.0\n")
	if !UsesMockey(sub) {
		t.Error("子目录向上找 go.mod 识别 mockey 失效")
	}
	write("module x\n")
	if UsesMockey(d) {
		t.Error("不依赖 mockey 的 go.mod 被误判")
	}
}

// fakeRunner 回放 `git remote get-url` 的结果。
type fakeRunner struct{ url string }

func (f fakeRunner) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{Stdout: []byte(f.url + "\n")}, nil
}

func TestRun(t *testing.T) {
	mock := t.TempDir()
	_ = os.WriteFile(filepath.Join(mock, "go.mod"), []byte("module x\nrequire github.com/bytedance/mockey v1\n"), 0o600)
	plain := t.TempDir()
	_ = os.WriteFile(filepath.Join(plain, "go.mod"), []byte("module y\n"), 0o600)
	base := func(extra map[string]string, r sysexec.Runner) *config.Config {
		env := map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent", "HARNESS_TEST_COMMAND_PATTERN": testPat}
		for k, v := range extra {
			env[k] = v
		}
		return config.Load(config.Options{Env: env, Runner: r})
	}
	cases := []struct {
		name string
		c    *config.Config
		cwd  string
		cmd  string
		want bool
	}{
		{"go.mod 依赖 mockey + 裸 go test → 拦", base(nil, nil), mock, "go test ./...", true},
		{"带 -gcflags → 放行", base(nil, nil), mock, `go test -gcflags="all=-l -N" ./...`, false},
		{"非 mockey 仓 → 放行", base(nil, nil), plain, "go test ./...", false},
		{"mockeyRepos 命中路径 → 拦", base(map[string]string{"HARNESS_MOCKEY_REPOS": filepath.Base(plain)}, nil), plain, "go test ./...", true},
		{"remote 仓名命中 → 拦", base(map[string]string{"HARNESS_MOCKEY_REPOS": "svc-a", "HARNESS_CMD_GIT": "git"},
			fakeRunner{"git@example.com:g/svc-a.git"}), plain, "go test ./...", true},
		{"没配 git 时不认 remote → 放行", base(map[string]string{"HARNESS_MOCKEY_REPOS": "svc-a"},
			fakeRunner{"git@example.com:g/svc-a.git"}), plain, "go test ./...", false},
		{"没配测试形态 → 放行", config.Load(config.Options{Env: map[string]string{"HOME": t.TempDir(),
			"HARNESS_HOOKS_CONFIG": "/nonexistent"}}), mock, "go test ./...", false},
	}
	for _, tc := range cases {
		p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Bash", Cwd: tc.cwd,
			ToolInput: map[string]any{"command": tc.cmd}}
		r := run(context.Background(), p, tc.c)
		if got := r.Kind == hookio.KindDeny; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %+v", tc.name, tc.want, r)
		}
	}
}

// 仓名按路径段整段相等比，不做子串匹配。
func TestPathSegmentsExact(t *testing.T) {
	s := pathSegments("/x/svc-a/b go test ./svc-ab/...")
	// @positive-control: svc-a 是完整路径段，必然命中
	if !s["svc-a"] || s["svc"] || !s["svc-ab"] {
		t.Errorf("路径段：%v", s)
	}
}
