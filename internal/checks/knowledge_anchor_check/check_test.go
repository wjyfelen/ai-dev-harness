package knowledge_anchor_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

const goSrc = "package p\n\ntype Order struct{}\n\nconst (\n\tLimit = 3\n)\n\nvar Rate = 1\n\nfunc Apply() {}\n\nfunc (o *Order) Total() int { local := 1; return local }\n\ntype Box struct {\n\tField int\n}\n\n// Ghost is only mentioned in a comment.\nvar s = \"Phantom\"\n"

func entry(status string, evidence ...string) string {
	return "---\ntype: base\nstatus: " + status + "\nevidence:\n" + strings.Join(evidence, "\n") + "\nowner: x\n---\n正文\n"
}

func runIn(args ...string) (int, string) {
	var out, errb bytes.Buffer
	rc := run(&registry.Env{Ctx: context.Background(), Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

func fixture(t *testing.T, md string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil || os.WriteFile(p, []byte(body), 0o644) != nil {
			t.Fatal("write fixture")
		}
	}
	write("src/p.go", goSrc)
	write("src/notes.txt", "see Apply here")
	write("src/bad.go", "package p\nfunc Apply( {")
	write("knowledge/e.md", md)
	return dir
}

func TestFixtures(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want int
	}{
		{"① 函数、方法、类型、常量、变量都能认出来 → 通过", entry("OFFICIAL",
			`  - code: "src/p.go#Apply 说明"`, `  - code: "src/p.go#Total 方法"`, `  - code: "src/p.go#Order 类型"`,
			`  - test: "src/p.go#Limit 常量"`, `  - code: src/p.go#Rate 变量`), 0},
		// @positive-control: ② 函数被改名后锚点必然失效；判成通过就是本门自己坏了。
		{"② 锚点指向的函数已改名 → 必须报", entry("OFFICIAL", `  - code: "src/p.go#ApplyCoupon 说明"`), 1},
		{"③ 锚点指向的文件不存在 → 必须报", entry("OFFICIAL", `  - code: "src/gone.go#Apply 说明"`), 1},
		{"④ 正式条目一条可重验锚点都没有 → 必须报", entry("OFFICIAL", `  - human: "x 2020-01-01 确认"`, `  - code: "other-repo origin/main a.go 说明"`), 1},
		{"⑤ 草稿条目不查 → 通过", entry("DRAFT", `  - code: "src/gone.go#Nope 说明"`), 0},
		{"⑥ 非 Go 文件按文本出现判定 → 通过", entry("OFFICIAL", `  - code: "src/notes.txt#Apply 说明"`), 0},
		{"⑦ 符号只在注释或别的名字里出现不算声明 → 必须报", entry("OFFICIAL", `  - code: "src/p.go#Ord 前缀不算"`), 1},
		{"⑨ 局部变量不是顶层声明 → 必须报", entry("OFFICIAL", `  - code: "src/p.go#local 局部变量"`), 1},
		{"⑩ 结构体字段不是顶层声明 → 必须报", entry("OFFICIAL", `  - code: "src/p.go#Field 字段"`), 1},
		{"⑪ 只在注释或字符串里出现 → 必须报", entry("OFFICIAL", `  - code: "src/p.go#Ghost 注释"`, `  - code: "src/p.go#Phantom 字符串"`), 1},
		{"⑫ Go 文件解析不了 → 必须报", entry("OFFICIAL", `  - code: "src/bad.go#Apply 坏文件"`), 1},
		{"⑧ 没有 frontmatter 的普通 md → 不看", "# 标题\n\nstatus: OFFICIAL\n", 0},
	}
	for _, c := range cases {
		rc, out := runIn(fixture(t, c.md))
		if rc != c.want {
			t.Errorf("%s: rc=%d want %d\n%s", c.name, rc, c.want, out)
		}
	}
}

func TestReportAndUsage(t *testing.T) {
	rc, out := runIn(fixture(t, entry("OFFICIAL", `  - code: "src/p.go#Gone 说明"`)))
	checks := []struct {
		name string
		ok   bool
	}{
		{"命中返回 1", rc == 1},
		{"报出文件与锚点", strings.Contains(out, "knowledge/e.md") && strings.Contains(out, "src/p.go#Gone")},
		{"告诉人怎么改", strings.Contains(out, "回到代码核实")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s:\n%s", c.name, out)
		}
	}
	if rc, _ := runIn(); rc != 2 {
		t.Error("缺参数应返回 2")
	}
	if rc, _ := runIn(filepath.Join(t.TempDir(), "nope")); rc != 2 {
		t.Error("目录不存在应返回 2")
	}
}

func TestPassMessageCounts(t *testing.T) {
	rc, out := runIn(fixture(t, entry("OFFICIAL", `  - code: "src/p.go#Apply 说明"`, `  - test: "src/p.go#Order 说明"`)))
	if rc != 0 || !strings.Contains(out, "1 篇正式条目、2 条锚点") {
		t.Fatalf("rc=%d %s", rc, out)
	}
}
