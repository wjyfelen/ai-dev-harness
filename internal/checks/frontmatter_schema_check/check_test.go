package frontmatter_schema_check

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

// 夹具表（①~⑧），每条单独一个目录跑整门。
func TestSelfTestFixtures(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want int
	}{
		{"① 正常：evidence 条目都在 evidence: 下 → 通过",
			"---\ntype: base\nowner: someone\nevidence:\n  - code: repo origin/main path/to/file.go 说明\n  - human: someone 2020-01-02 确认了正文某条断言\nanchors: [\"FUNC:Foo\"]\n---\n正文\n", 0},
		// @positive-control: ② ③ 两条真凶形状（条目掉在 owner: 之后 / evidence: 之前）必然命中；判成通过就是本门自己坏了。
		{"② 真凶形状：evidence 条目掉在 owner: 之后 → 必须报",
			"---\ntype: base\nevidence:\n  - code: repo origin/main a.go 说明\nowner: someone\n  - code: repo origin/main b.go 掉出去的那条\n---\n正文\n", 1},
		{"③ 真凶形状：条目掉在 evidence: 之前 → 必须报",
			"---\ntype: faq\nupdated_at: 2020-01-01\n  - human: someone 2020-01-01 确认了正文某条断言\nevidence:\n  - code: repo origin/main a.go 说明\n---\n正文\n", 1},
		{"④ 空 evidence 块 → 必须报", "---\ntype: base\nevidence:\nowner: someone\n---\n正文\n", 1},
		{"⑤ anchors/tags/source_env 下的列表项 → 不许误报",
			"---\ntype: base\nsource_env:\n  - code\n  - prod\ntags:\n  - 缓存\nanchors:\n  - FUNC:Foo\n---\n正文\n", 0},
		{"⑥ 没有 frontmatter 的普通 md → 不看", "# 标题\n\n  - 这是正文里的列表，不是 frontmatter\n", 0},
		{"⑦ evidence 条目挂到 anchors 下 → 必须报",
			"---\ntype: base\nevidence:\n  - code: repo origin/main a.go 说明\nanchors: [FUNC:Foo]\n  - code: repo origin/main b.go 掉到 anchors 下的那条\n  - issue: REQ-1 2020-01-01 说明\n---\n正文\n", 1},
		{"⑧ anchors 下真正的锚点 → 不许误报",
			"---\ntype: base\nevidence:\n  - code: repo origin/main a.go 说明\nanchors:\n  - FUNC:Foo\n  - TABLE:bar_tbl\n---\n正文\n", 0},
	}
	for _, c := range cases {
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, "x.md"), []byte(c.md), 0o600); err != nil {
			t.Fatal(err)
		}
		if rc, out := runIn(d); rc != c.want {
			t.Errorf("%s：期望退出码 %d 实得 %d\n%s", c.name, c.want, rc, out)
		}
	}
}

func TestDetails(t *testing.T) {
	f := ScanText("k.md", "---\ntype: base\nevidence:\n  - code: a\nowner: x\n  - code: b\n---\n")
	g := ScanText("k.md", "---\nevidence:\n  - code: a\ntags:\n  - dep: x\n---\n")
	checks := []struct {
		name string
		ok   bool
	}{
		{"行号口径：frontmatter 第 1 段从 2 起算", len(f) == 1 && f[0].Line == 7 && f[0].Key == "owner" && f[0].Snippet == "- code: b"},
		{"挂错列表键应注明", len(g) == 1 && g[0].Key == "tags（应为 evidence）"},
		{"没有闭合的 frontmatter 不看", ScanText("k.md", "---\nonly one fence\n") == nil},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：f=%+v g=%+v", c.name, f, g)
		}
	}
}

func TestRunEdges(t *testing.T) {
	d := t.TempDir()
	for _, p := range []string{".git/x.md", "node_modules/y.md"} {
		_ = os.MkdirAll(filepath.Join(d, filepath.Dir(p)), 0o700)
		_ = os.WriteFile(filepath.Join(d, p), []byte("---\nowner: x\n  - code: a\n---\n"), 0o600)
	}
	_ = os.WriteFile(filepath.Join(d, "bin.md"), []byte{'-', '-', '-', 0xff, 0xfe}, 0o600)
	rc0, out0 := runIn(d)
	_ = os.WriteFile(filepath.Join(d, "bad.md"), []byte("---\nevidence:\nowner: x\n---\n"), 0o600)
	rc1, out1 := runIn(d)
	rcNone, _ := runIn()
	rcFile, _ := runIn(filepath.Join(d, "bad.md"))
	checks := []struct {
		name string
		ok   bool
	}{
		{".git / node_modules / 非 UTF-8 应跳过", rc0 == 0 && strings.Contains(out0, "✅")},
		{"空 evidence 应报整块", rc1 == 1 && strings.Contains(out1, "  bad.md\n      挂在 `evidence:` 下：(evidence: 键下一条都没有)")},
		{"没给目录应是 2", rcNone == 2},
		{"参数不是目录应是 2", rcFile == 2},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s（out0=%s out1=%s）", c.name, out0, out1)
		}
	}
}
