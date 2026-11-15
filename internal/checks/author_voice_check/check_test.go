package author_voice_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func runIn(args ...string) (int, string) {
	var out, errb bytes.Buffer
	rc := run(&registry.Env{Ctx: context.Background(), Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

// 夹具表。本机路径夹具用拼接：整串字面量会被 local-path-check 当真命中。
func TestSelfTestFixture(t *testing.T) {
	d := t.TempDir()
	docs := filepath.Join(d, "docs")
	if err := os.MkdirAll(filepath.Join(docs, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		// @positive-control: 夹具 a~d 四条必然是作者视角，抓不到就只可能是本门坏了（正则改坏）。
		"a.html": "<h2>研发体系（2020-01-01 建成）</h2>\n",
		"b.html": "<p>以上是汇报主体，以下是实现细节，备查用。</p>\n",
		"c.html": "<p>方案在 /" + "Users/alice/code/x 里</p>\n",
		"d.html": "<p>脚本在 /" + "home/bob/work/y 下</p>\n",
		// 反例：§16 明确说要留的
		"e.html": "<p>只在 review 时问两句（2020-01-01 定）：</p>\n",
		"f.html": "<p>口径：2020-01-02 某次修复，三道关各抓 1 个</p>\n",
		"g.html": "<p>2020-01-03 查证：各仓 CI 零安全关键字</p>\n",
		"h.html": "<p>仓库地址 https://example.com/users/x/repo</p>\n",
		// 补充：子目录也扫；非 html 不扫
		"sub/i.html": "<p>本文档为内部记录</p>\n",
		"j.md":       "以上是\n",
	}
	for n, s := range files {
		if err := os.WriteFile(filepath.Join(docs, n), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rc, out := runIn(d)
	if rc != 1 {
		t.Fatalf("有真命中却整体没红（rc=%d）：\n%s", rc, out)
	}
	for _, x := range []string{"a.html:1  [建设日志]", "b.html:1  [文档旁白]", "c.html:1  [本机绝对路径]", "d.html:1  [本机绝对路径]", "sub/i.html:1  [文档旁白]"} {
		if !strings.Contains(out, "docs/"+x) {
			t.Errorf("该命中却没命中：%s\n%s", x, out)
		}
	}
	for _, x := range []string{"e.html", "f.html", "g.html", "h.html", "j.md"} {
		if strings.Contains(out, "docs/"+x) {
			t.Errorf("%s 是反例，不该命中", x)
		}
	}
	if !strings.Contains(out, "5 处作者视角内容") {
		t.Errorf("计数不符：\n%s", out)
	}
}

func TestEdges(t *testing.T) {
	if rc, out := runIn(t.TempDir()); rc != 0 || !strings.Contains(out, "跳过") {
		t.Fatalf("没有 docs 应跳过并绿，rc=%d %s", rc, out)
	}
	cases := []struct {
		line string
		want int
	}{
		{"以下是" + strings.Repeat("字", 14) + "备查", 1},
		{"以下是" + strings.Repeat("字", 15) + "备查", 0},
		{"以下是。备查", 0},
		{"汇报到这里为止", 1},
		{"（2020-01-01   建成）", 1},
		{"/" + "Users/Alice/x", 0}, // 大写开头不是本机用户名形态（原 grep 区分大小写）
	}
	for _, c := range cases {
		if got := len(ScanFile("x", c.line)); got != c.want {
			t.Errorf("%q：期望 %d 得 %d", c.line, c.want, got)
		}
	}
	d := t.TempDir()
	_ = os.MkdirAll(filepath.Join(d, "docs"), 0o700)
	_ = os.WriteFile(filepath.Join(d, "docs", "ok.html"), []byte("<p>干净</p>"), 0o600)
	if rc, out := runIn(d); rc != 0 || !strings.Contains(out, "无作者视角内容") {
		t.Fatalf("干净页面应绿，rc=%d %s", rc, out)
	}
}
