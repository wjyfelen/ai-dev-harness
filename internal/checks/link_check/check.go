// Package link_check 查 markdown 里的**仓内相对链接**指到的文件还在不在。
//
// 为什么值得进 CI：规则 / 文档 / skill / 工具互相引用成一张网，断链的失败方式很隐蔽——
// 文件挪走了，引用它的那句话还在，读的人点过去 404，于是以为「这条判据没了」。
//
// 查两种链接：
//
//	① 仓内相对链接 [](path.md) —— http(s)://、mailto:、#锚点、<…>、带变量的（$、{{）跳过；
//	   以 / 开头的按仓根（扫描根）相对
//	② wikilink [[名字]] —— Obsidian 风格，按**文件名**（不含 .md）在全仓找；
//	   [[名字|显示文本]] 与 [[名字#小节]] 都只取 | 和 # 之前那段
//
// 🔴 为什么要查 ②：[[...]] 若不在检查范围内，文件改名后点过去 404，而流水线照样绿。
// 锚点部分（#section）不校验——md 标题里有中文和 emoji，锚点生成规则各家不同，强校验必然误报。
//
// 退出码：0 = 全通；1 = 有断链；2 = 工具自己坏了（扫描根走不下去）。
// 用法：harness check link-check [扫描根目录，默认当前目录]
package link_check

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "link-check"

var (
	linkRe = regexp.MustCompile(`\]\(([^)]*)\)`)
	wikiRe = regexp.MustCompile(`\[\[([^\]]*)\]\]`)
)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "markdown 仓内相对链接与 wikilink 断链", Status: registry.Implemented, Run: run,
	})
}

// mdFiles 是扫描根下全部 .md 文件的显示路径（root + "/" + 相对路径；跳过 .git / node_modules，按字典序）。
func mdFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != root && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// skipTarget 是不进检查的链接目标：外链、锚点、尖括号、带变量的。
func skipTarget(t string) bool {
	for _, p := range []string{"http://", "https://", "mailto:", "#", "<"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return strings.Contains(t, "$") || strings.Contains(t, "{{")
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Report 是一次检查的计数。
type Report struct {
	Checked, Bad, WChecked, WBad int
}

// Scan 跑两种检查，断链行写到 w。error = 工具自身坏了。
func Scan(root string, w io.Writer) (Report, error) {
	var r Report
	files, err := mdFiles(root)
	if err != nil {
		return r, err
	}
	names := map[string]bool{}
	for _, f := range files {
		names[strings.TrimSuffix(filepath.Base(f), ".md")] = true
	}
	for _, md := range files {
		b, err := os.ReadFile(md)
		if err != nil {
			continue // 读不了的单个文件跳过
		}
		lines := strings.Split(string(b), "\n")
		show := strings.TrimPrefix(md, "./")
		relLinks(root, md, show, lines, w, &r)
		wikiLinks(show, lines, names, w, &r)
	}
	return r, nil
}

func relLinks(root, md, show string, lines []string, w io.Writer, r *Report) {
	dir := filepath.Dir(md)
	for _, ln := range lines {
		for _, m := range linkRe.FindAllStringSubmatch(ln, -1) {
			target := m[1]
			if target == "" || skipTarget(target) {
				continue
			}
			path, _, _ := strings.Cut(target, "#")
			if path == "" {
				continue
			}
			r.Checked++
			full := dir + "/" + path
			if strings.HasPrefix(path, "/") {
				full = root + path
			}
			if !exists(full) {
				fmt.Fprintf(w, "🔴 %s → %s\n", show, target)
				r.Bad++
			}
		}
	}
}

func wikiLinks(show string, lines []string, names map[string]bool, w io.Writer, r *Report) {
	for _, ln := range lines {
		for _, m := range wikiRe.FindAllStringSubmatch(ln, -1) {
			name, _, _ := strings.Cut(m[1], "|")
			name, _, _ = strings.Cut(name, "#")
			name = strings.TrimRight(name, " \t\r\n\v\f")
			if name == "" {
				continue
			}
			r.WChecked++
			if !names[name] {
				fmt.Fprintf(w, "🔴 %s → [[%s]]  （全仓没有叫 %s.md 的文件）\n", show, name, name)
				r.WBad++
			}
		}
	}
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	r, err := Scan(root, e.Stdout)
	if err != nil {
		fmt.Fprintf(e.Stdout, "🔴 link-check：扫描根走不下去，结果不可信：%v\n", err)
		return 2
	}
	fmt.Fprintln(e.Stdout, "")
	fmt.Fprintf(e.Stdout, "link-check：查了 %d 条仓内相对链接，断链 %d 条\n", r.Checked, r.Bad)
	fmt.Fprintf(e.Stdout, "            查了 %d 条 wikilink，断链 %d 条\n", r.WChecked, r.WBad)
	if r.Bad+r.WBad == 0 {
		return 0
	}
	fmt.Fprintln(e.Stdout, "   文件挪了就同步改引用；确实不该有的引用直接删。")
	fmt.Fprintln(e.Stdout, "   （仓外引用写成完整 URL，就不会进这个检查——仓外路径本来也校验不了）")
	return 1
}
