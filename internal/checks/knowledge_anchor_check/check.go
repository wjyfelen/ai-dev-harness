// Package knowledge_anchor_check 是知识条目证据锚点的重验门：让知识跟着代码改，而不是靠人想起来。
//
// 🔴 为什么要有：知识条目写完就开始过期——函数改名、删除、挪文件，条目照样读得通，
// 只是说的已经不是现在的代码。没有机械检查，过期知识与新鲜知识在输出上长得一模一样（rules/always-on.md §0.6）。
//
// 判据（只查 `status: OFFICIAL` 的条目，草稿与模版不查）：
//
//	① evidence 里形如 `- code: "<仓内路径>#<符号> 说明"` / `- test: "<路径>#<符号> 说明"` 的锚点：
//	   路径必须存在；Go 文件里必须在顶层声明了该符号（go/parser 判 func / 方法 / type / var / const），其他文件里必须出现该符号文本
//	② 条目里一条可重验的锚点都没有 → 报：没有锚点的知识，代码怎么变都不会有人知道它过期了
//
// 不带 `#` 的 code 证据（如指向别的仓库）不在本门重验范围内，但不能是条目唯一的证据。
//
// 用法：harness check knowledge-anchor-check <仓库根>。退出码：0 通过 / 1 命中 / 2 用法错或工具坏了。
package knowledge_anchor_check

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "knowledge-anchor-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "正式知识条目引用的代码符号必须存在",
		Status: registry.Implemented, Run: run})
}

var (
	statusRe = regexp.MustCompile(`(?m)^status:\s*["']?OFFICIAL["']?\s*$`)
	anchorRe = regexp.MustCompile(`^\s+-\s*(code|test)\s*:\s*["']?([^\s"'#]+)#([A-Za-z_][A-Za-z0-9_]*)`)
)

// Finding 是一处失效锚点。Anchor 为空表示整篇没有可重验的锚点。
type Finding struct {
	File   string
	Anchor string
	Why    string
}

// Result 汇总一次扫描。
type Result struct {
	Entries  int
	Anchors  int
	Findings []Finding
}

func frontmatter(text string) (string, bool) {
	if !strings.HasPrefix(text, "---") {
		return "", false
	}
	parts := strings.SplitN(text, "---", 3)
	if len(parts) < 3 {
		return "", false
	}
	return parts[1], true
}

// declares 判断 src 是否声明了 sym。Go 源码用 go/parser 只认顶层声明（func / 方法 / type / var / const），
// 局部变量、结构体字段、注释与字符串里的同名文本都不算；其他文件看文本出现。
func declares(path, src, sym string) (bool, error) {
	if !strings.HasSuffix(path, ".go") {
		return strings.Contains(src, sym), nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return false, err
	}
	for _, d := range f.Decls {
		if declNames(d)[sym] {
			return true, nil
		}
	}
	return false, nil
}

// declNames 列出一条顶层声明引入的名字。
func declNames(d ast.Decl) map[string]bool {
	names := map[string]bool{}
	switch d := d.(type) {
	case *ast.FuncDecl:
		names[d.Name.Name] = true
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			switch sp := spec.(type) {
			case *ast.TypeSpec:
				names[sp.Name.Name] = true
			case *ast.ValueSpec:
				for _, n := range sp.Names {
					names[n.Name] = true
				}
			}
		}
	}
	return names
}

// CheckEntry 检查一篇条目；root 是仓库根，rel 是条目相对路径。不是正式条目时返回 ok=false。
func CheckEntry(root, rel, text string) (anchors int, out []Finding, ok bool) {
	fm, has := frontmatter(text)
	if !has || !statusRe.MatchString(fm) {
		return 0, nil, false
	}
	for _, line := range strings.Split(fm, "\n") {
		m := anchorRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		anchors++
		if why := verify(root, m[2], m[3]); why != "" {
			out = append(out, Finding{rel, m[2] + "#" + m[3], why})
		}
	}
	if anchors == 0 {
		out = append(out, Finding{rel, "", "正式条目没有任何可重验的 code / test 锚点"})
	}
	return anchors, out, true
}

func verify(root, path, sym string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return "文件不存在"
	}
	found, err := declares(path, string(b), sym)
	if err != nil {
		return "Go 文件解析失败：" + err.Error()
	}
	if !found {
		return "文件里找不到符号 " + sym
	}
	return ""
}

// Scan 遍历 root 下全部 md 条目。
func Scan(root string) (Result, error) {
	var r Result
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		n, found, ok := CheckEntry(root, filepath.ToSlash(rel), string(b))
		if ok {
			r.Entries++
			r.Anchors += n
			r.Findings = append(r.Findings, found...)
		}
		return nil
	})
	return r, err
}

func report(w io.Writer, r Result) {
	fmt.Fprintf(w, "🔴 knowledge-anchor-check：%d 处知识锚点失效\n\n", len(r.Findings))
	for _, f := range r.Findings {
		if f.Anchor == "" {
			fmt.Fprintf(w, "  %s\n      %s\n", f.File, f.Why)
			continue
		}
		fmt.Fprintf(w, "  %s\n      %s：%s\n", f.File, f.Anchor, f.Why)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "为什么这是错的：条目引用的代码已经改名、删除或挪走，条目说的不再是现在的代码，")
	fmt.Fprintln(w, "而读的人（尤其是 AI）分辨不出它过期了（rules/always-on.md §0.6「死知识」）。")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "怎么改：回到代码核实这篇条目的结论是否仍成立——成立就把锚点改到新位置；")
	fmt.Fprintln(w, "不成立就改结论，或把 status 降为 DRAFT 退出正式区。不要只改锚点让门变绿。")
}

func run(e *registry.Env) int {
	if len(e.Args) != 1 {
		fmt.Fprintln(e.Stdout, "用法：harness check knowledge-anchor-check <仓库根>")
		return 2
	}
	if fi, err := os.Stat(e.Args[0]); err != nil || !fi.IsDir() {
		fmt.Fprintf(e.Stdout, "用法：第一个参数要是目录，收到：%s\n", e.Args[0])
		return 2
	}
	r, err := Scan(e.Args[0])
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 knowledge-anchor-check 遍历失败：%v\n", err)
		return 2
	}
	if len(r.Findings) > 0 {
		report(e.Stdout, r)
		return 1
	}
	fmt.Fprintf(e.Stdout, "✅ knowledge-anchor-check：%d 篇正式条目、%d 条锚点全部存在\n", r.Entries, r.Anchors)
	return 0
}
