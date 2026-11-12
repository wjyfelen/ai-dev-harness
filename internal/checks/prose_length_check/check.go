// Package prose_length_check 是「对外 HTML 页面里不许有一大坨字」的门。
//
// 判据：docs/*.html 里单个 <p> 元素的纯文字（去标签、去空白）> 220 字 → 命中，列出行号与开头 50 字。
// 🔴 为什么是长度而不是「有没有结构」：结构是主观的，长度是客观的（docs/writing/writing.md §12）。
// 只扫 HTML、不扫 markdown：仓里的 .md 第一读者是 AI，这条治的是给人看的页面。
//
// 用法：harness check prose-length-check <仓目录>。退出码：0 无超标 / 1 有超标 / 2 用法错。
package prose_length_check

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "prose-length-check"

// Limit 是单段字数上限。
const Limit = 220

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "对外 HTML 页面单个 <p> 不超过 220 字",
		Status: registry.Implemented, Run: run})
}

var (
	paraRe = regexp.MustCompile(`(?s)<p\b[^>]*>(.*?)</p>`)
	tagRe  = regexp.MustCompile(`<[^>]+>`)
)

// Finding 是一处超长段落。
type Finding struct {
	File  string // 相对根
	Line  int
	Chars int
	Head  string // 开头 50 字
}

func stripSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// ScanFile 找出一份 HTML 里超过 Limit 字的 <p>。
func ScanFile(rel, src string) []Finding {
	var out []Finding
	for _, m := range paraRe.FindAllStringSubmatchIndex(src, -1) {
		t := []rune(stripSpace(tagRe.ReplaceAllString(src[m[2]:m[3]], "")))
		if len(t) <= Limit {
			continue
		}
		h := t
		if len(h) > 50 {
			h = h[:50]
		}
		out = append(out, Finding{File: rel, Line: strings.Count(src[:m[0]], "\n") + 1, Chars: len(t), Head: string(h)})
	}
	return out
}

// Scan 扫 <root>/docs/*.html；没有页面 → files=0。
func Scan(root string) (findings []Finding, files int, err error) {
	paths, err := filepath.Glob(filepath.Join(root, "docs", "*.html"))
	if err != nil {
		return nil, 0, err
	}
	sort.Strings(paths)
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, 0, err
		}
		rel, _ := filepath.Rel(root, p)
		findings = append(findings, ScanFile(filepath.ToSlash(rel), string(b))...)
	}
	return findings, len(paths), nil
}

func report(w io.Writer, findings []Finding) {
	fmt.Fprintln(w)
	fmt.Fprintf(w, "🔴 上面 %d 处段落超过 %d 字。改法二选一，不许原样留着：\n", len(findings), Limit)
	fmt.Fprintln(w, "   · 内容本来就有结构（并列项 / 对比 / 判据+说明）→ 改成表格")
	fmt.Fprintln(w, "   · 真的是一段推理 → 拆成 3~4 个短段，或 ①②③ 分行")
	fmt.Fprintln(w, "   判据：docs/writing/writing.md §12 机械自查")
	fmt.Fprintln(w, "   ⚠️ 改的时候用「唯一命中」的替换器，别用短锚点 str.index ——")
	fmt.Fprintln(w, "      同一段话常在页面里出现两次，改对一处、覆盖掉另一处（结果是一处改对、另一处被整段覆盖）")
}

func run(e *registry.Env) int {
	if len(e.Args) == 0 || e.Args[0] == "" {
		fmt.Fprintln(e.Stderr, "用法：harness check prose-length-check <仓目录>")
		return 2
	}
	fmt.Fprintf(e.Stdout, "── 段落长度检查（上限 %d 字/段）\n", Limit)
	findings, files, err := Scan(e.Args[0])
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 prose-length-check 读不了文件：%v\n", err)
		return 2
	}
	if files == 0 {
		fmt.Fprintln(e.Stdout, "  （没有 docs/*.html，跳过——本仓没有对外页面）")
	}
	for _, f := range findings {
		fmt.Fprintf(e.Stdout, "  🔴 %s:%d  %d 字  %s…\n", f.File, f.Line, f.Chars, f.Head)
	}
	if len(findings) > 0 {
		report(e.Stdout, findings)
		return 1
	}
	fmt.Fprintf(e.Stdout, "✅ prose-length-check：没有超过 %d 字的段落\n", Limit)
	return 0
}
