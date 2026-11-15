package registry_check_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	rc "github.com/wjyfelen/ai-dev-harness/internal/checks/registry_check"
	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"

	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/all"
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/all"
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/all"
)

func repoRoot(t *testing.T) string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(f), "..", "..", ".."))
}

// 本仓自己必须合规：go test 即跑本门，不用等 CI。
func TestRepoIsClean(t *testing.T) {
	var out, errb bytes.Buffer
	c, _ := registry.LookupCheck(rc.Name)
	code := c.Run(&registry.Env{Ctx: context.Background(), Config: config.Load(config.Options{Env: map[string]string{}}),
		Args: []string{repoRoot(t)}, Stdout: &out, Stderr: &errb})
	if code != 0 {
		t.Fatalf("本仓不合规（exit %d）：\n%s%s", code, out.String(), errb.String())
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestViolations(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n")
	write(t, root, rc.HooksDoc, "# hooks\n- `good-hook`\n")
	write(t, root, rc.ToolsDoc, "# tools\n")
	write(t, root, ".gitlab-ci.yml", "x:\n  script:\n    - go run ./cmd/harness check mounted-check .\n")
	write(t, root, "internal/hooks/good_hook/h.go", "package good_hook\n")
	write(t, root, "internal/hooks/good_hook/h_test.go", "package good_hook\n// @positive-control: 必然命中\nfunc TestX(t *testing.T) {}\n")
	write(t, root, "internal/hooks/no_test/h.go",
		"package no_test\nimport \"os/exec\"\nimport \"os\"\nvar _ = exec.Command\nvar e = os.Getenv(\"X\")\n"+
			"var re = `(?:^|[\\n;&|(]\\s*)git\\s+(?:-C\\s+\\S+\\s+)?commit`\nvar ok = `(?:^|[;&])(?:\\w+=\\S+\\s+)*git\\s+push`\n")
	write(t, root, "internal/hooks/no_marker/h_test.go", "package no_marker\nfunc TestY(t *testing.T) {}\n")
	write(t, root, "internal/checks/unmounted_check/c.go", "package unmounted_check\n")
	write(t, root, "internal/checks/unmounted_check/c_test.go", "package unmounted_check\n// @positive-control: x\nfunc TestZ(t *testing.T) {}\n")
	write(t, root, "internal/checks/mounted_check/c_test.go", "package mounted_check\n// @positive-control: x\nfunc TestZ(t *testing.T) {}\n")
	write(t, root, "internal/tools/rotten_tool/t_test.go", "package rotten_tool\nfunc TestQ(t *testing.T) {}\n")
	items := []rc.Item{
		{Kind: "hooks", Name: "good-hook", Implemented: true},
		{Kind: "hooks", Name: "no-test", Implemented: true, UsesGitLab: true},
		{Kind: "hooks", Name: "no-marker", Implemented: true},
		{Kind: "hooks", Name: "missing-dir", Implemented: false},
		{Kind: "checks", Name: "unmounted-check", Implemented: true},
		{Kind: "checks", Name: "mounted-check", Implemented: true},
		{Kind: "tools", Name: "rotten-tool", Implemented: true, TestExempt: "缺夹具"},
	}
	rep, err := rc.Scan(root, items)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(rep.Violations, "\n")
	// @positive-control: 每条判据各一个必然命中的夹具；少一条就是那条判据失效了
	for _, want := range []string{
		"hooks/no-test：已实现但没有 _test.go", "hooks/no-test：访问 GitLab 却没声明阳性对照",
		"hooks/no-marker：测试里没有带说明的 `@positive-control:`", "hooks/missing-dir：约定目录",
		"internal/hooks/no_test/h.go：import os/exec", "os.Getenv", "不认 `VAR=x git …` 前缀",
		"checks/unmounted-check：已实现却没被任何 CI 配置调用", "tools/rotten-tool：已有测试却仍登记 TestExempt",
		"hooks/no-test：没在 docs/dev/hooks.md 登记", "tools/rotten-tool：没在 docs/dev/tools.md 登记",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("缺命中：%s\n全部：\n%s", want, all)
		}
	}
	for _, clean := range []string{"hooks/good-hook", "checks/mounted-check", "no_test/h.go:7"} {
		if strings.Contains(all, clean) {
			t.Errorf("误报 %s：\n%s", clean, all)
		}
	}
	if !strings.Contains(all, "no_test/h.go:6") {
		t.Errorf("第 6 行的无前缀正则应命中：\n%s", all)
	}
	if len(rep.Placeholders["hooks"]) != 1 {
		t.Errorf("未实现计数：%v", rep.Placeholders)
	}
}

// 登记页不存在（被挪走 / 改名）→ 红，不许静默跳过。
func TestMissingRegistryDoc(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n")
	write(t, root, "internal/hooks/h/h_test.go", "package h\n// @positive-control: x\nfunc TestX(t *testing.T) {}\n")
	rep, err := rc.Scan(root, []rc.Item{{Kind: "hooks", Name: "h", Implemented: true}, {Kind: "hooks", Name: "h2", Implemented: false}})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(rep.Violations, "\n")
	// @positive-control: 有钩子注册项、docs/dev/hooks.md 不存在 → 必然命中「登记页读不到」，且只报一次
	if strings.Count(all, "登记页 docs/dev/hooks.md 读不到") != 1 {
		t.Errorf("登记页缺失应报且只报一次：\n%s", all)
	}
}

func TestBrokenRoot(t *testing.T) {
	if _, err := rc.Scan(t.TempDir(), nil); err == nil {
		t.Fatal("没有 go.mod 的目录 → 工具自身坏了（exit 2）")
	}
}
