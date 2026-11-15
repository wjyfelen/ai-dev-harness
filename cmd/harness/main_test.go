package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func repoRoot() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(f), "..", ".."))
}

func call(env map[string]string, stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: env, Home: env["HOME"]})
	code := run(context.Background(), args, strings.NewReader(stdin), &out, &errb, c)
	return code, out.String(), errb.String()
}

func TestHookSubcommand(t *testing.T) {
	deny := `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"cmd | tail -3; echo $?"}}`
	// @positive-control: 启用后必然 deny；不出就是入口没接上注册表
	code, out, _ := call(map[string]string{"HARNESS_HOOKS_ENABLE": "exit-code-pipe-guard"}, deny, "hook", "exit-code-pipe-guard")
	if code != 0 || !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("启用后应 deny：%d %s", code, out)
	}
	for _, args := range [][]string{{"hook", "exit-code-pipe-guard"}, {"hook", "no-such-hook"}, {"hook"}} {
		if code, out, errs := call(map[string]string{"HARNESS_SELF_TEST": "1"}, deny, args...); code != 0 || out+errs != "" {
			t.Errorf("%v：默认关闭 / 未知钩子必须零输出 exit 0，得 %d %q %q", args, code, out, errs)
		}
	}
}

func TestCheckToolListSubcommands(t *testing.T) {
	none := map[string]string{}
	// 「未实现的门 exit 2」用测试自己注册的占位门，不拿某个真实门名当占位样本
	const ph = "cmd-test-placeholder-check"
	if _, ok := registry.LookupCheck(ph); !ok {
		registry.RegisterCheck(registry.PlaceholderCheck(ph, "cmd/harness/main_test.go"))
	}
	const pt = "cmd-test-placeholder-tool"
	if _, ok := registry.LookupTool(pt); !ok {
		registry.RegisterTool(registry.PlaceholderTool(pt, "cmd/harness/main_test.go"))
	}
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"未实现的门必须 exit 2，不冒充绿", []string{"check", ph}, 2, "尚未实现"},
		{"未知门 exit 2", []string{"check", "nope"}, 2, ""},
		{"--describe 打印契约", []string{"tool", pt, "--describe"}, 0, `"status": "未实现"`},
		{"未实现的工具 exit 2", []string{"tool", pt}, 2, ""},
		{"list 列出事件", []string{"list"}, 0, "PostToolUse:Bash Stop"},
		{"list 列出门", []string{"list"}, 0, "registry-check"},
		{"未知子命令 exit 2", []string{"bogus"}, 2, ""},
	}
	for _, tc := range cases {
		code, out, errs := call(none, "", tc.args...)
		if code != tc.code || !strings.Contains(out+errs, tc.want) {
			t.Errorf("%s：得 %d %s %s", tc.name, code, out, errs)
		}
	}
	if _, out, _ := call(none, "", "list"); strings.Count(out, "\nhook ") < 29 {
		t.Errorf("list 要列出全部钩子：\n%s", out)
	}
}

func TestInstallDryRunWritesNothing(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(t.TempDir(), "harness")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": home}
	code, out, errs := call(env, "", "install", "--home", repoRoot(), "--bin", bin)
	if code != 0 || !strings.Contains(out, "预演结束") {
		t.Fatalf("预演应 exit 0：%d %s %s", code, out, errs)
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Fatalf("预演不许写任何文件，HOME 下有 %d 项", len(ents))
	}
	if code, _, _ := call(env, "", "install", "--check", "--home", repoRoot(), "--bin", bin); code != 1 {
		t.Errorf("没装时 --check 应 exit 1，得 %d", code)
	}
	if code, _, _ := call(env, "", "install", "--bogus"); code != 2 {
		t.Error("未知参数 exit 2")
	}
	tmp := filepath.Join(os.TempDir(), "go-build123", "b001", "exe", "harness")
	if code, _, errs := call(env, "", "install", "--apply", "--home", repoRoot(), "--bin", tmp); code != 2 || !strings.Contains(errs, "go run") {
		t.Errorf("go run 的临时二进制不许 --apply：%d %s", code, errs)
	}
}

// 显式 --home / $HARNESS_HOME 也要过仓根特征校验：指到 ~/.claude 这类目录直接拒绝，一个字节都不写。
func TestInstallRejectsNonRepoHome(t *testing.T) {
	home := t.TempDir()
	claude := filepath.Join(home, ".claude")
	if err := os.MkdirAll(filepath.Join(claude, "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"node ` + filepath.Join(claude, "hooks", "x.js") + `"}]}]}}`
	if err := os.WriteFile(filepath.Join(claude, "settings.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "harness")
	_ = os.WriteFile(bin, []byte("x"), 0o755)
	env := map[string]string{"HOME": home}
	// @positive-control: --home 指到不是仓根的目录必须 exit 2；放行就是校验没生效
	code, _, errs := call(env, "", "install", "--apply", "--home", claude, "--bin", bin)
	env["HARNESS_HOME"] = claude
	code2, _, _ := call(env, "", "install", "--apply", "--bin", bin)
	b, _ := os.ReadFile(filepath.Join(claude, "settings.json"))
	if code != 2 || code2 != 2 || !strings.Contains(errs, "不是本仓根") || string(b) != seed {
		t.Errorf("非仓根的 --home / HARNESS_HOME 必须拒绝且不写：%d %d %s\n%s", code, code2, errs, b)
	}
}
