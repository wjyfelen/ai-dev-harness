package skills_registry_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// mk 构造夹具：names 建 SKILL.md，rows 进「## 现有 skill」表，extra 写顶层 README.md。
func mk(t *testing.T, names, rows []string, extra string) string {
	t.Helper()
	d := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(d, "skills"), 0o700))
	for _, n := range names {
		must(os.MkdirAll(filepath.Join(d, "skills", n), 0o700))
		must(os.WriteFile(filepath.Join(d, "skills", n, "SKILL.md"), []byte("# "+n+"\n"), 0o600))
	}
	body := "# skills\n\n## 现有 skill\n\n| skill | 触发 |\n|---|---|\n"
	for _, n := range rows {
		body += "| [" + n + "](" + n + "/SKILL.md) | x |\n"
	}
	body += "\n## 安装\n"
	must(os.WriteFile(filepath.Join(d, "skills", "README.md"), []byte(body), 0o600))
	if extra != "" {
		must(os.WriteFile(filepath.Join(d, "README.md"), []byte(extra), 0o600))
	}
	return d
}

func withHTML(t *testing.T, d, html string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(d, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "docs", "overview.html"), []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func check(t *testing.T, d string) []string {
	t.Helper()
	p, err := Check(d)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func anyHas(p []string, subs ...string) bool {
	for _, x := range p {
		ok := true
		for _, s := range subs {
			ok = ok && strings.Contains(x, s)
		}
		if ok {
			return true
		}
	}
	return false
}

var ab, abc = []string{"a", "b"}, []string{"a", "b", "c"}

// 用例表（①~㉑）。
func TestSelfTestCases(t *testing.T) {
	d3 := mk(t, ab, ab, "")
	for _, n := range ab {
		_ = os.Remove(filepath.Join(d3, "skills", n, "SKILL.md"))
	}
	d4 := mk(t, []string{"a"}, []string{"a"}, "")
	_ = os.Rename(filepath.Join(d4, "skills"), filepath.Join(d4, "skillz"))
	_ = os.MkdirAll(filepath.Join(d4, "skills"), 0o700)
	_ = os.Rename(filepath.Join(d4, "skillz", "README.md"), filepath.Join(d4, "skills", "README.md"))
	d5 := mk(t, ab, ab, "")
	f5 := filepath.Join(d5, "skills", "README.md")
	b5, _ := os.ReadFile(f5)
	_ = os.WriteFile(f5, []byte(strings.Replace(string(b5), "## 现有 skill", "## 现有的 skill", 1)), 0o600)
	d6 := t.TempDir()
	_ = os.WriteFile(filepath.Join(d6, "README.md"), []byte("现有 9 个工具\n"), 0o600)

	p2 := check(t, mk(t, abc, ab, ""))
	p7, p8, p9 := check(t, d3), check(t, d4), check(t, d5)
	cases := []struct {
		name string
		ok   bool
		got  []string
	}{
		{"① 对齐时不该报", len(check(t, mk(t, ab, ab, ""))) == 0, nil},
		// @positive-control: 目录里多一个 skill 而登记表没跟 —— 这是本门存在的唯一理由，必然命中。
		{"② 目录多出的 skill 必须抓", len(p2) == 1 && strings.Contains(p2[0], "skills/c/"), p2},
		{"③ 表里的幽灵条目必须抓", anyHas(check(t, mk(t, []string{"a"}, []string{"a", "zz"}, "")), "zz", "不存在"), nil},
		{"④ 计数漂移必须抓（散文）", anyHas(check(t, mk(t, abc, abc, "现有 2 个 skill\n")), "写着 2 个 skill"), nil},
		{"④ 计数漂移必须抓（SVG/正文）", anyHas(check(t, mk(t, abc, abc, "<p>2 个协议 skill · 台账</p>\n")), "写着 2 个 skill"), nil},
		{"④ 计数漂移必须抓（表格单元格）", anyHas(check(t, mk(t, abc, abc, "<tr><td><b>协议 skill</b></td><td>2 个</td></tr>\n")), "写着 2 个 skill"), nil},
		{"⑤ 计数正确时不许误报", len(check(t, mk(t, abc, abc, "现有 3 个 skill\n"))) == 0, nil},
		{"⑥ 没有 skills/ 的仓不该报", len(check(t, d6)) == 0, nil},
		{"⑦ 删光 SKILL.md 但登记表还在 → 必须红", len(p7) == 1 && strings.Contains(p7[0], "读不到") && strings.Contains(p7[0], "skills/ 目录=True，登记表=True"), p7},
		{"⑧ skills/ 改名但登记表还在 → 必须红", len(p8) == 1 && strings.Contains(p8[0], "读不到"), p8},
		{"⑨ 小节锚点被改 → 报锚点问题", len(p9) == 1 && strings.Contains(p9[0], "锚点"), p9},
		{"⑩ 枚举式计数漂必须抓", anyHas(check(t, mk(t, abc, abc, "skill 名单现有 2 个：`a`（甲）、`b`（乙）、`c`（丙）\n")), "写着 2 个 skill"), nil},
		{"⑪ 枚举式名单少一个必须抓", anyHas(check(t, mk(t, abc, abc, "skill 名单现有 3 个：`a`（甲）、`b`（乙）\n")), "没有 c"), nil},
		{"⑫ 枚举式登记正确时不许误报", len(check(t, mk(t, ab, ab, "skill 名单现有 2 个：`a`（甲）、`b`（乙）\n"))) == 0, nil},
		{"⑬ 枚举别的资产时不许误报", len(check(t, mk(t, ab, ab, "现有 9 个工具：`tool-x`、`tool-y`\n"))) == 0, nil},
		{"⑭ 枚举整片过期必须抓", anyHas(check(t, mk(t, abc, abc, "**规范的可执行形态**：skill 由触发词自动加载。现有 3 个：`old-x`（甲）、`old-y`（乙）\n")), "没有任何当前 skill"), nil},
		{"⑮ 只顺带提及一个 skill 名时不许误报", len(check(t, mk(t, []string{"foo-skill", "bar"}, []string{"foo-skill", "bar"}, "现有 5 个：alpha、beta（详见 `foo-skill` 的判据）\n"))) == 0, nil},
	}
	for _, c := range cases {
		if !c.ok {
			t.Errorf("%s —— 实际：%q", c.name, c.got)
		}
	}
}

func TestHTMLCases(t *testing.T) {
	row := func(body string) []string { return check(t, withHTML(t, mk(t, ab, ab, ""), body+"\n")) }
	cases := []struct {
		name string
		ok   bool
	}{
		{"⑯ HTML 枚举里缺名字必须抓", anyHas(row(`<tr><td><b>协议 skill</b></td><td>2 个</td><td><code>a</code> 甲 · <code>stale-b</code> 乙</td></tr>`), "HTML 枚举里没有 b")},
		{"⑰ HTML 枚举正确时不许误报", len(row(`<tr><td><b>协议 skill</b></td><td>2 个</td><td><code>a</code> 甲 · <code>b</code> 乙</td></tr>`)) == 0},
		{"⑱ HTML 枚举整片过期必须抓", anyHas(row(`<tr><td><b>协议 skill</b></td><td>2 个</td><td><code>old-a</code> 甲 · <code>old-b</code> 乙</td></tr>`), "没有任何当前 skill")},
		{"⑲ 非 skill 枚举行（案例表里的仓名）不许误报", len(row(`<tr><td><b>⓪ 分支</b></td><td>几个 skill 软链过去，整天读的都是旧版</td><td><code>repo-a</code> 停在 <code>other-branch</code></td></tr>`)) == 0},
		{"㉑ HTML 计数格漂移必须抓", anyHas(row(`<tr><td><b>skill 清单</b></td><td>9 个</td><td><code>a</code> 甲 · <code>b</code> 乙</td></tr>`), "HTML 枚举写 9 个，实际 2 个")},
	}
	for _, c := range cases {
		if !c.ok {
			t.Error(c.name)
		}
	}
	variants := []string{
		`<tr><td><strong>协议 skill</strong></td><td>2 个</td><td><code>a</code> · <code>stale-b</code></td></tr>`,
		`<tr><td><b class="k">协议 skill</b></td><td class="n">2 个</td><td><code>a</code> · <code>stale-b</code></td></tr>`,
		"<tr><td><b>协议 skill</b></td>\n<td>2 个</td>\n<td><code>a</code> · <code>stale-b</code></td></tr>",
		`<tr><td><b>协议 skill</b></td><td>&nbsp;2 个</td><td><code>a</code> · <code>stale-b</code></td></tr>`,
		"<tr>\n<td><b>协议 skill</b></td><td>2 个</td><td><code>a</code> · <code>stale-b</code></td>\n</tr>",
	}
	for k, v := range variants {
		if !anyHas(row(v), "HTML 枚举里没有 b") {
			t.Errorf("⑳ HTML 版式变体 %d 仍须当枚举查", k+1)
		}
	}
}

func runIn(args ...string) (int, string) {
	var out, errb bytes.Buffer
	rc := run(&registry.Env{Ctx: context.Background(), Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

func TestRunOutput(t *testing.T) {
	if rc, out := runIn(mk(t, ab, ab, "")); rc != 0 || !strings.Contains(out, "✅ skill 登记与目录一致") {
		t.Fatalf("一致应绿：%d %s", rc, out)
	}
	rc, out := runIn("--x", mk(t, abc, ab, ""))
	if rc != 1 || !strings.Contains(out, "  - skills/c/ 存在") || !strings.Contains(out, "\n\n判据：") {
		t.Fatalf("漂移应红并列出：%d %s", rc, out)
	}
	d := mk(t, ab, ab, "")
	if err := os.WriteFile(filepath.Join(d, "x.md"), []byte("现有 2 个 skill\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if rc, _ := runIn(d); rc != 2 {
			t.Errorf("读不了文件应是 2（工具没跑成），得 %d", rc)
		}
	}
}
