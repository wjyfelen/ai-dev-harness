package knowledge_evidence

import (
	"bufio"
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

type snippet struct {
	kind, text string
	line       int
}

// Preserve the source expression. Never infer a unit or evaluate dynamic values.
func extract(file, src string) (map[string][]snippet, error) {
	set := token.NewFileSet()
	tree, err := parser.ParseFile(set, file, src, 0)
	if err != nil {
		return nil, err
	}
	out := map[string][]snippet{}
	cut := func(n ast.Node) string { return src[set.Position(n.Pos()).Offset:set.Position(n.End()).Offset] }
	for _, decl := range tree.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		sym := file + "#" + fn.Name.Name
		if fn.Recv != nil {
			sym += "@" + strings.TrimPrefix(cut(fn.Recv.List[0].Type), "*")
		}
		add := func(kind string, n ast.Node) {
			out[sym] = append(out[sym], snippet{kind, cut(n), set.Position(n.Pos()).Line})
		}
		add("function", fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.IfStmt:
				if x.Init != nil {
					add("if_init", x.Init)
				}
				add("condition", x.Cond)
			case *ast.ForStmt:
				if x.Cond != nil {
					add("condition", x.Cond)
				}
			case *ast.CaseClause:
				for _, expr := range x.List {
					add("case", expr)
				}
			case *ast.ReturnStmt:
				add("return", x)
			case *ast.BasicLit:
				add("literal", x)
			case *ast.Ident:
				if x.Obj != nil && x.Obj.Kind == ast.Con {
					if spec, ok := x.Obj.Decl.(*ast.ValueSpec); ok && len(spec.Values) > 0 {
						add("constant", spec)
					}
				}
			}
			return true
		})
	}
	return out, nil
}

var testRef = regexp.MustCompile(`(?m)^ +-[ ]+test:[ ]*["']?([a-zA-Z0-9_./-]+_test\.go)#(Test[a-zA-Z0-9_]+(?:/[^\s"']+)*)(?:["' \t]|$)`)

func (b *bundle) testFacts(e *registry.Env, doc, body string, run bool, suites map[string]map[string]string) {
	header, _, _ := strings.Cut(strings.ReplaceAll(body, "\r\n", "\n"), "\n---")
	refs := testRef.FindAllStringSubmatch(header, -1)
	if len(refs) == 0 {
		b.Gaps = append(b.Gaps, "NO_TEST "+doc)
	}
	for _, ref := range refs {
		file, name := ref[1], ref[2]
		sym := file + "#" + name
		status := "missing"
		if fs.ValidPath(file) {
			data, err := git(e, "show", b.After+":"+file)
			src, parseErr := extract(file, data)
			top, _, _ := strings.Cut(name, "/")
			if err == nil && parseErr == nil && len(src[file+"#"+top]) > 0 {
				status = "not_run"
				if run {
					dir := path.Dir(file)
					if suites[dir] == nil {
						suites[dir] = suite(e, dir)
					}
					status = suites[dir][name]
					if status == "" {
						status = "unverified"
					}
				}
			}
		}
		if status != "pass" {
			b.Gaps = append(b.Gaps, "TEST_"+strings.ToUpper(status)+" "+doc+" "+sym)
		}
		b.add(fact{Revision: b.After, Document: doc, Symbol: sym, Kind: "test", Text: status})
	}
}
func suite(e *registry.Env, dir string) map[string]string {
	cmd, ok := e.Config.Need("go")
	if !ok {
		return map[string]string{}
	}
	result, err := e.Config.Runner().Run(e.Ctx, sysexec.Cmd{Path: cmd, Args: []string{"test", "-json", "-count=1", "./" + dir}, Timeout: 3 * time.Minute})
	return outcomes(result.Stdout, err == nil)
}
func outcomes(data []byte, ok bool) map[string]string {
	rows := map[string]string{}
	scan := bufio.NewScanner(bytes.NewReader(data))
	passed := false
	for scan.Scan() {
		var event struct{ Action, Test string }
		if json.Unmarshal(scan.Bytes(), &event) != nil {
			return map[string]string{}
		}
		if event.Test == "" {
			if event.Action == "pass" {
				passed = true
			}
			continue
		}
		switch event.Action {
		case "pass", "skip", "fail":
			rows[event.Test] = event.Action
		}
	}
	if !ok || !passed || scan.Err() != nil {
		for k, v := range rows {
			if v == "pass" {
				rows[k] = "suite_failed"
			}
		}
	}
	return rows
}
