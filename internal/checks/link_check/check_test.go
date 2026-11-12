package link_check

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

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: []string{root}, Stdout: &out, Stderr: &errb})
	return code, out.String() + errb.String()
}

// 夹具表。
func TestSelfTestFixtures(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "bad", "sub", "b.md"), "# b\n")
	writeFile(t, filepath.Join(d, "bad", "a.md"),
		"[ok](sub/b.md) [ok2](sub/b.md#x) [gone](missing.md) [ext](https://example.com/x.md) [anchor](#y) [[b]] [[nope]] [[b|显示]]\n")
	writeFile(t, filepath.Join(d, "good", "sub", "b.md"), "# b\n")
	writeFile(t, filepath.Join(d, "good", "a.md"), "[ok](sub/b.md) [root](/sub/b.md) [[b#小节]] [var]($X/y.md)\n")

	code, out := runCheck(t, filepath.Join(d, "bad"))
	checks := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 夹具目录里的两条断链（相对链接 missing.md、wikilink [[nope]]）必然报出，漏一条就是本门坏了
		{"有断链应 exit 1", code == 1},
		{"相对断链 missing.md 报出", strings.Contains(out, "a.md → missing.md")},
		{"wikilink 断链 [[nope]] 报出", strings.Contains(out, "[[nope]]")},
		{"存在的目标 / 外链不误报", !strings.Contains(out, "→ sub/b.md") && !strings.Contains(out, "example.com") && !strings.Contains(out, "[[b]]")},
		{"计数：相对链接查了 3 条断 1 条", strings.Contains(out, "查了 3 条仓内相对链接，断链 1 条")},
		{"计数：wikilink 查了 3 条断 1 条", strings.Contains(out, "查了 3 条 wikilink，断链 1 条")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：\n%s", c.name, out)
		}
	}
	if code, out := runCheck(t, filepath.Join(d, "good")); code != 0 {
		t.Errorf("全通的目录应 exit 0，实得 %d：\n%s", code, out)
	}
}

func TestEdges(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "x.md"), strings.Join([]string{
		"[mail](mailto:a@b.c) [lt](<a b.md>) [tpl]({{x}}/a.md) [empty]() [hash](#)",
		"[[ ]] [[   spaced   ]]",
		"[dirlink](sub) [up](../outside-nope.md)",
	}, "\n"))
	writeFile(t, filepath.Join(d, "sub", "spaced.md"), "")
	writeFile(t, filepath.Join(d, ".git", "y.md"), "[gone](nope.md)\n")
	writeFile(t, filepath.Join(d, "node_modules", "z.md"), "[gone](nope.md)\n")
	code, out := runCheck(t, d)
	if code != 1 || !strings.Contains(out, "→ ../outside-nope.md") || strings.Count(out, "🔴") != 2 {
		t.Errorf("期望只报 ../outside-nope.md 与 [[   spaced]] 两条：%d\n%s", code, out)
	}
	if !strings.Contains(out, "[[   spaced]]") {
		t.Errorf("wikilink 只去尾部空白，首部空白保留：\n%s", out)
	}
	if code, _ := runCheck(t, filepath.Join(d, "nope")); code != 2 {
		t.Errorf("扫描根不存在应 exit 2，实得 %d", code)
	}
}
