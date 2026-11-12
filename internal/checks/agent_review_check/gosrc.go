package agent_review_check

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/textscan"
)

// Go 源码的调用点判据（本仓代码全部是 Go，只扫 .js/.sh 会让本门在自己仓里失明）：
//
//	起 agent 的调用点 = 下面两种调用之一，且「调用本身的源码」或「所在函数体」匹配 agent 标识：
//	  - `<x>.Run(ctx, sysexec.Cmd{…})`（外部命令的唯一注入点；第二个参数是 Cmd 字面量，
//	    或所在函数里出现 `sysexec.Cmd`）
//	  - `exec.Command(…)` / `exec.CommandContext(…)`（绕过注入点的直调，同样认）
//	  agent 标识：内置认 `claude` 与 `AgentCLI(`（config 的可配置 agent CLI 入口——CLI 名改了也认得出），
//	  HARNESS_AGENT_CALL_PATTERN 追加。
//	标注规则与 .js/.sh 相同：调用点**上方 5 行内（含本行）**要有 `@agent-role:`；draft 必配 review；solo 必写理由。
//	Go 多一条：往上找不越过所在函数的起始行（含其文档注释）——上一个函数里的标注不算数。
//	包装函数：调用点所在函数（如 `runAgent`）本身没标注时，把它当「起 agent 的函数」——它在同包里
//	（导出的另认 `<包名>.<函数>(`）的**每个调用处**都必须有标注；调用处也没标注就再往上一层，
//	一直到有标注或无处可退（报红）。这样「一个 runAgent、两条腿各自标注」的写法不用在包装函数里撒谎。
//	不扫 `_test.go`、vendor/、testdata/：测试用假 Runner，不起真 agent。

// goFile 是一个已解析的 Go 源文件。
type goFile struct {
	path, dir string
	lines     []string
	fset      *token.FileSet
	file      *ast.File
}

// goSite 是一个待核标注的调用点。fn 是所在顶层函数名（没有 = ""）；
// floor 是所在函数的起始行（有文档注释从注释算起）——标注不许从上一个函数「借」过来。
type goSite struct {
	f     *goFile
	line  int
	floor int
	fn    string
	depth int
}

// maxWrapDepth 是包装函数最多往上追几层（防环、防爆炸）。
const maxWrapDepth = 4

func isGoSource(rel string) bool {
	if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "vendor" || seg == "testdata" {
			return false
		}
	}
	return true
}

func parseGo(files []textscan.File) ([]*goFile, error) {
	var out []*goFile
	for _, f := range files {
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f.Path, strings.Join(f.Lines, "\n"), parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("解析 %s 失败：%v", f.Path, err)
		}
		out = append(out, &goFile{path: f.Path, dir: path.Dir(f.Rel), lines: f.Lines, fset: fset, file: af})
	}
	return out, nil
}

func (g *goFile) line(p token.Pos) int { return g.fset.Position(p).Line }

// floorOf 是函数的起始行：有文档注释从注释算起。
func (g *goFile) floorOf(fd *ast.FuncDecl) int {
	if fd.Doc != nil {
		return g.line(fd.Doc.Pos())
	}
	return g.line(fd.Pos())
}

// text 是 [from, to] 行的源码。
func (g *goFile) text(n ast.Node) string {
	a, b := g.line(n.Pos()), g.line(n.End())
	var sb strings.Builder
	for i := a; i <= b; i++ {
		sb.WriteString(at(g.lines, i))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// eachCall 遍历每个顶层函数里的调用（fn 为函数名）。
func (g *goFile) eachCall(visit func(fn *ast.FuncDecl, call *ast.CallExpr)) {
	for _, d := range g.file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				visit(fd, call)
			}
			return true
		})
	}
}

func isCmdLit(e ast.Expr) bool {
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return false
	}
	switch t := cl.Type.(type) {
	case *ast.SelectorExpr:
		return t.Sel.Name == "Cmd"
	case *ast.Ident:
		return t.Name == "Cmd"
	}
	return false
}

// isExecCall：Run(ctx, Cmd{…}) 或 exec.Command / exec.CommandContext。
func isExecCall(call *ast.CallExpr, fnText string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "Run":
		return len(call.Args) == 2 && (isCmdLit(call.Args[1]) || strings.Contains(fnText, "sysexec.Cmd"))
	case "Command", "CommandContext":
		x, ok := sel.X.(*ast.Ident)
		return ok && x.Name == "exec"
	}
	return false
}

// launchSites 是直接起 agent 的调用点。
func launchSites(g *goFile, agent *regexp.Regexp) []goSite {
	var out []goSite
	g.eachCall(func(fd *ast.FuncDecl, call *ast.CallExpr) {
		fnText := g.text(fd.Body)
		if isExecCall(call, fnText) && (agent.MatchString(g.text(call)) || agent.MatchString(fnText)) {
			out = append(out, goSite{f: g, line: g.line(call.Pos()), floor: g.floorOf(fd), fn: fd.Name.Name})
		}
	})
	return out
}

// callsTo 判 call 是不是在调包装函数 fn（定义在 dir 包里，包名 pkg）。
func callsTo(call *ast.CallExpr, g *goFile, dir, pkg, fn string) bool {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return g.dir == dir && f.Name == fn
	case *ast.SelectorExpr:
		if f.Sel.Name != fn {
			return false
		}
		if g.dir == dir {
			return true
		}
		x, ok := f.X.(*ast.Ident)
		return ok && ast.IsExported(fn) && x.Name == pkg
	}
	return false
}

// callersOf 是包装函数 s.fn 的全部调用处（不含它自己体内的递归调用）。
func callersOf(files []*goFile, s goSite) []goSite {
	pkg := s.f.file.Name.Name
	var out []goSite
	for _, g := range files {
		g.eachCall(func(fd *ast.FuncDecl, call *ast.CallExpr) {
			if (g.dir == s.f.dir && fd.Name.Name == s.fn) || !callsTo(call, g, s.f.dir, pkg, s.fn) {
				return
			}
			out = append(out, goSite{f: g, line: g.line(call.Pos()), floor: g.floorOf(fd), fn: fd.Name.Name, depth: s.depth + 1})
		})
	}
	return out
}

// goScan 是 Go 源码那一半的累加结果。
type goScan struct {
	files   []*goFile
	states  map[*goFile]*fileState
	callers map[string][]goSite // 包装函数 → 调用处（memo）
}

func (s *goScan) state(g *goFile) *fileState {
	if s.states[g] == nil {
		s.states[g] = &fileState{}
	}
	return s.states[g]
}

// wrapperCallers 取包装函数的调用处；第一次取到时才返回（同一包装函数的调用处只核一遍）。
func (s *goScan) wrapperCallers(site goSite) (callers []goSite, first bool) {
	key := site.f.dir + "\x00" + site.fn
	if cs, ok := s.callers[key]; ok {
		return cs, false
	}
	cs := callersOf(s.files, site)
	s.callers[key] = cs
	return cs, true
}

// visit 核一个调用点；没标注就沿包装函数往上找。
func (s *goScan) visit(site goSite, w io.Writer) []goSite {
	st := s.state(site.f)
	if annotated(site.f.path, site.f.lines, site.line, site.floor, st, w) {
		return nil
	}
	if site.fn != "" && site.depth < maxWrapDepth {
		callers, first := s.wrapperCallers(site)
		if len(callers) > 0 {
			if first {
				return callers
			}
			return nil
		}
	}
	fmt.Fprintf(w, "🔴 %s:%d 起 agent，但上方 %d 行内没有 @agent-role 标注、所在函数 %s 也没有被标注的调用处 —— 没人知道谁复核它\n",
		site.f.path, site.line, Window, site.fn)
	st.bad = true
	return nil
}

// ScanGo 扫已读入的 Go 源文件：返回（命中文件数、直接调用点数）；解析失败 = 门自己坏了。
func ScanGo(files []textscan.File, agent *regexp.Regexp, w io.Writer) (bad, direct int, err error) {
	parsed, err := parseGo(files)
	if err != nil {
		return 0, 0, err
	}
	s := &goScan{files: parsed, states: map[*goFile]*fileState{}, callers: map[string][]goSite{}}
	var queue []goSite
	for _, g := range parsed {
		queue = append(queue, launchSites(g, agent)...)
	}
	direct = len(queue)
	for len(queue) > 0 {
		site := queue[0]
		queue = append(queue[1:], s.visit(site, w)...)
	}
	for _, g := range parsed {
		if st := s.states[g]; st != nil && finishFile(g.path, st, w) {
			bad++
		}
	}
	return bad, direct, nil
}
