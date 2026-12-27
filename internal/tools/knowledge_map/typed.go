package knowledge_map

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Resolve only in-scope files. Never invoke go list, download packages or load plugins.
type localTypes struct {
	set      *token.FileSet
	files    map[string][]*ast.File
	packages map[string]*types.Package
	info     *types.Info
}

func (l *localTypes) Import(name string) (*types.Package, error) {
	if p, ok := l.packages[name]; ok {
		if p == nil {
			return nil, fmt.Errorf("import cycle %s", name)
		}
		return p, nil
	}
	if name == "unsafe" {
		return types.Unsafe, nil
	}
	if len(l.files[name]) == 0 {
		return nil, fmt.Errorf("outside source %s", name)
	}
	l.packages[name] = nil
	cfg := types.Config{Importer: l, Error: func(error) {}} // use only successfully resolved objects
	p, err := cfg.Check(name, l.set, l.files[name], l.info)
	if p == nil {
		return nil, err
	}
	l.packages[name] = p
	return p, nil
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+"?([^"\s]+)`)

func (g graph) resolve(mod []byte, sources map[string][]byte) error {
	m := moduleLine.FindSubmatch(mod)
	if m == nil {
		return fmt.Errorf("missing module path")
	}
	l := &localTypes{token.NewFileSet(), map[string][]*ast.File{}, map[string]*types.Package{},
		&types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}}
	files := make([]string, 0, len(sources))
	for p := range sources {
		files = append(files, p)
	}
	sort.Strings(files)
	for _, p := range files {
		f, err := parser.ParseFile(l.set, p, sources[p], 0)
		if err != nil {
			return err
		}
		pkg := path.Join(string(m[1]), path.Dir(p))
		l.files[pkg] = append(l.files[pkg], f)
	}
	names := make([]string, 0, len(l.files))
	for name := range l.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := l.Import(name); err != nil {
			return err
		}
	}
	byPos := map[token.Pos]string{}
	bodies := map[string]*ast.BlockStmt{}
	methods := map[string][]*types.Func{}
	for _, name := range names {
		for _, file := range l.files[name] {
			for _, d := range file.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil || fn.Name.Name == "init" {
					continue
				}
				obj, _ := l.info.Defs[fn.Name].(*types.Func)
				pos := l.set.PositionFor(fn.Pos(), false)
				id := pos.Filename + "#" + fn.Name.Name
				if fn.Recv != nil {
					t := fn.Recv.List[0].Type
					if star, ok := t.(*ast.StarExpr); ok {
						t = star.X
					}
					id += "@" + string(sources[pos.Filename][l.set.PositionFor(t.Pos(), false).Offset:l.set.PositionFor(t.End(), false).Offset])
					if obj != nil {
						methods[obj.Name()] = append(methods[obj.Name()], obj)
					}
				}
				if g[id] == nil || obj == nil {
					return fmt.Errorf("cannot resolve declaration %s", id)
				}
				byPos[obj.Pos()] = id
				bodies[id] = fn.Body
			}
		}
	}
	for id, body := range bodies {
		b := g[id]
		b.Calls = nil
		direct, possible := map[string]bool{}, map[string]bool{}
		ast.Inspect(body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if f, ok := l.info.Uses[x].(*types.Func); ok {
					if target := byPos[f.Pos()]; target != "" {
						direct[target] = true
					}
				}
			case *ast.SelectorExpr:
				sel := l.info.Selections[x]
				if sel == nil {
					// A missing receiver type cannot disambiguate local methods.
					if l.info.Uses[x.Sel] == nil && len(methods[x.Sel.Name]) > 0 {
						b.Dispatch = append(b.Dispatch, l.set.PositionFor(x.Pos(), false).Line)
						for _, method := range methods[x.Sel.Name] {
							possible[byPos[method.Pos()]] = true
						}
					}
					return true
				}
				iface, ok := sel.Recv().Underlying().(*types.Interface)
				if !ok {
					return true
				}
				if _, ok := sel.Obj().(*types.Func); !ok {
					return true
				}
				b.Dispatch = append(b.Dispatch, l.set.PositionFor(x.Pos(), false).Line)
				for _, method := range methods[x.Sel.Name] {
					sig := method.Type().(*types.Signature)
					receiver := sig.Recv().Type()
					if types.Implements(receiver, iface) || types.Implements(types.NewPointer(receiver), iface) {
						possible[byPos[method.Pos()]] = true
					}
				}
			}
			return true
		})
		for dest := range direct {
			b.Calls = append(b.Calls, dest)
		}
		for dest := range possible {
			if dest != "" {
				b.Candidates = append(b.Candidates, dest)
			}
		}
		sort.Strings(b.Calls)
		sort.Strings(b.Candidates)
	}
	return nil
}

func (b *block) impactTargets() []string {
	if len(b.Candidates) == 0 {
		return b.Calls
	}
	return append(append([]string{}, b.Calls...), b.Candidates...)
}

// Dispatch lines are review locations, not proof of a concrete receiver.
func (r report) DispatchGaps() []string {
	seen := map[string]bool{}
	for _, ids := range r.Entries {
		for _, id := range ids {
			if b := r.Blocks[id]; b != nil && len(b.Dispatch) > 0 {
				seen[fmt.Sprintf("INTERFACE_REVIEW %s lines=%v candidates=%s", id, b.Dispatch, strings.Join(b.Candidates, ","))] = true
			}
		}
	}
	var out []string
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
