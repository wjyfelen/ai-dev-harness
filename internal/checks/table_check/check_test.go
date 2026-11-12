package table_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func runCheck(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
	return code, out.String() + errb.String()
}

func dirWith(t *testing.T, name, body string) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

// 用例表（四项），并补边界。
func TestSelfTestCases(t *testing.T) {
	cases := []struct {
		name string
		body string
		code int
	}{
		// @positive-control: 数据行比表头多一列的 bad.md 必然命中，放行就只可能是本门坏了
		{"不齐必抓", "| a | b |\n|---|---|\n| 1 | 2 | 3 |\n", 1},
		{"对齐不误判", "| a | b |\n|---|---|\n| 1 | 2 |\n", 0},
		{"转义竖线不误报", "| a | b |\n|---|---|\n| Write\\|Edit | 2 |\n", 0},
		{"行内代码里的裸竖线必抓（GFM 下它就是列分隔符）", "| a | b |\n|---|---|\n| x | `foo aa|bb` |\n", 1},
		// ── 补边界 ──
		{"表头与分隔行不齐", "| a | b | c |\n|---|---|\n| 1 | 2 |\n", 1},
		{"对齐冒号分隔行", "| a | b |\n|:--|--:|\n| 1 | 2 |\n", 0},
		{"缩进的表格照样查", "  | a | b |\n  |---|---|\n  | 1 |\n", 1},
		{"表格后的正文不算数据行", "| a | b |\n|---|---|\n| 1 | 2 |\n\n正文 | 竖线\n", 0},
		{"单列分隔行（cols<=1）不算表", "| a |\n|\n| 1 | 2 |\n", 0},
		{"文件只有两行不查", "| a | b |\n|---|---|", 0},
		{"Windows 换行也认", "| a | b |\r\n|---|---|\r\n| 1 | 2 | 3 |\r\n", 1},
	}
	for _, c := range cases {
		code, out := runCheck(t, dirWith(t, "x.md", c.body))
		if code != c.code {
			t.Errorf("%s：期望 exit %d 实得 %d\n%s", c.name, c.code, code, out)
		}
	}
}

// skipFixture 是带 .git / node_modules / 非 UTF-8 干扰项的目录（这些都不许被扫）。
func skipFixture(t *testing.T) string {
	d := dirWith(t, "bad.md", "| a | b |\n|---|---|\n| "+strings.Repeat("长", 100)+" | 2 | 3 |\n")
	for _, sub := range []string{".git", "node_modules"} {
		if err := os.MkdirAll(filepath.Join(d, sub), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, sub, "y.md"), []byte("| a |\n|---|---|\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d, "latin1.md"), []byte("| a |\n|---|---|\n\xff\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOutputAndSkips(t *testing.T) {
	d := skipFixture(t)
	code, out := runCheck(t, d)
	checks := []struct {
		name string
		ok   bool
	}{
		{"exit 1", code == 1},
		{"行号与列数", strings.Contains(out, "bad.md:3 数据行 4 列 ≠ 表头 3 列")},
		{"摘录按字符截 88 个", strings.Contains(out, "    | "+strings.Repeat("长", 86)+"\n")},
		{".git / node_modules / 非 UTF-8 不扫", !strings.Contains(out, "y.md") && !strings.Contains(out, "latin1")},
		{"计数", strings.Contains(out, "🔴 table-check：1 处列数不齐")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：\n%s", c.name, out)
		}
	}
	if code, out := runCheck(t, "--describe"); code != 0 || !strings.Contains(out, `"read_only":true`) {
		t.Errorf("--describe：%d %s", code, out)
	}
	if code, _ := runCheck(t, filepath.Join(d, "nope")); code != 2 {
		t.Errorf("目录不存在应 exit 2，实得 %d", code)
	}
}
