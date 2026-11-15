package prose_length_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func runIn(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	rc := run(&registry.Env{Ctx: context.Background(), Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 夹具表，并补边界。
func TestSelfTestFixture(t *testing.T) {
	d := t.TempDir()
	long := strings.Repeat("判据必须可执行否则等于没写。", 20)
	// @positive-control: 一个超长 <p> 的 a.html 必然命中，抓 0 就只可能是本门坏了。
	write(t, filepath.Join(d, "docs", "a.html"), "<p>"+long+"</p>\n")
	// 不该抓：短段落 + 表格里的长内容（表格本来就是正确改法）
	write(t, filepath.Join(d, "docs", "b.html"), "<p>短段落。</p>\n<table><tr><td>"+long+"</td></tr></table>\n")
	rc, out := runIn(t, d)
	if rc != 1 || strings.Count(out, "  🔴 ") != 1 || !strings.Contains(out, "docs/a.html:1  280 字") {
		t.Fatalf("期望恰好抓到 1 处（超长 p），rc=%d：\n%s", rc, out)
	}
}

func TestEdges(t *testing.T) {
	d := t.TempDir()
	if rc, out := runIn(t, d); rc != 0 || !strings.Contains(out, "没有 docs/*.html，跳过") || !strings.Contains(out, "✅") {
		t.Fatalf("没有页面应跳过并绿，rc=%d：\n%s", rc, out)
	}
	if rc, _ := runIn(t); rc != 2 {
		t.Fatalf("没给目录应是用法错 2，得 %d", rc)
	}
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"恰好 220 字不算", "<p>" + strings.Repeat("字", 220) + "</p>", 0},
		{"221 字算", "<p>" + strings.Repeat("字", 221) + "</p>", 1},
		{"标签与空白（含全角空格）不计", "<p class=x>" + strings.Repeat("字　 <b>x</b>", 110) + "</p>", 0},
		{"跨行段落按起始行报", "\n\n<p>\n" + strings.Repeat("字", 230) + "\n</p>", 1},
		{"<pre> 不是 <p>", "<pre>" + strings.Repeat("字", 300) + "</pre>", 0},
	}
	for _, c := range cases {
		if got := ScanFile("x.html", c.src); len(got) != c.want {
			t.Errorf("%s：期望 %d 处，得 %+v", c.name, c.want, got)
		}
	}
	if f := ScanFile("x.html", "\n\n<p>\n"+strings.Repeat("字", 230)+"\n</p>"); len(f) != 1 || f[0].Line != 3 || len([]rune(f[0].Head)) != 50 {
		t.Errorf("行号应为 3、开头取 50 字，得 %+v", f)
	}
}
