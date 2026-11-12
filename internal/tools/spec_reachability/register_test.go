package spec_reachability

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// 用例表（纯遍历部分）。
func TestWalk(t *testing.T) {
	fx := map[string]string{
		"README.md":          "[a](docs/a.md)",
		"docs/a.md":          "[b](../docs/sub/b.md)", // 🔴 带 .. 的相对路径必须解析对（防字符集剥前缀）
		"docs/sub/b.md":      "无出链",
		"docs/orphan.md":     "没人链到我",
		"rules/always-on.md": "[c](../docs/c.md)",
		"docs/c.md":          "x",
		"skills/s/SKILL.md":  "[d](../../docs/d.md#节)",
		"docs/d.md":          "x [ext](https://example.com/e.md) [self](./e.md)",
		"docs/e.md":          "x",
		"docs/README.md":     "目录索引页不算孤儿",
		"README.zh-CN.md":    "[f](docs/f.md)",
		"docs/f.md":          "x",
	}
	var files []string
	for k := range fx {
		files = append(files, k)
	}
	seen, orphans := Walk(files, func(p string) string { return fx[p] })
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: docs/orphan.md 没有任何入口链到——判不出孤儿就只可能是本工具坏了
		{"孤儿必抓", contains(orphans, "docs/orphan.md")},
		{"README → a → ../sub/b 两跳可达（.. 解析正确）", seen["docs/sub/b.md"]},
		{"rules/ 是入口", seen["docs/c.md"]},
		{"中文 README.zh-CN.md 也是入口", seen["docs/f.md"]},
		{"skills/ 是入口，链接带 #锚点也认", seen["docs/d.md"]},
		{"./ 前缀的相对链接可达", seen["docs/e.md"]},
		{"目录 README 不算孤儿", !contains(orphans, "docs/README.md")},
		{"只有一个孤儿", len(orphans) == 1},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s：orphans=%v", tc.name, orphans)
		}
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// 端到端：真 git 仓（无 origin 时退到 HEAD）。
func TestEndToEnd(t *testing.T) {
	d := t.TempDir()
	git(t, d, "init", "-q")
	git(t, d, "config", "user.email", "t@t")
	git(t, d, "config", "user.name", "t")
	env := map[string]string{"HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH")}
	call := func(env map[string]string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir()})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	ce, oe, _ := call(env, "--repo", d)
	_ = os.WriteFile(filepath.Join(d, "README.md"), []byte("[a](a.md)"), 0o600)
	_ = os.WriteFile(filepath.Join(d, "a.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(d, "lost.md"), []byte("x"), 0o600)
	git(t, d, "add", ".")
	git(t, d, "commit", "-qm", "v1")
	c1, o1, _ := call(env, "--repo", d, "--json")
	c2, o2, _ := call(env, "--repo", d)
	c3, _, e3 := call(env, "--repo", d, "--ref", "nope")
	c4, _, e4 := call(map[string]string{}, "--repo", d)
	cases := []struct {
		name string
		ok   bool
	}{
		{"空仓（无提交）→ 跳过而不是报工具坏了", all(ce == 0, strings.Contains(oe, "还没有任何提交，跳过"))},
		{"端到端：无 origin 退到 HEAD 并抓到孤儿", all(c1 == 1, strings.Contains(o1, `"ref": "HEAD"`), strings.Contains(o1, `"orphans": [`+"\n"+`    "lost.md"`))},
		{"人读输出", all(c2 == 1, strings.Contains(o2, "3 份 md，从入口（README + rules/ + skills/）可达 2 份"), strings.Contains(o2, "   lost.md"))},
		{"读不到 ref → 2", all(c3 == 2, strings.Contains(e3, "读不到"))},
		{"没配 git → 跳过 exit 0", all(c4 == 0, strings.Contains(e4, "⏭ 未配置 git"))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s\n%s", tc.name, o1, o2)
		}
	}
}
