// Package knowledge_map links reviewed business entries to Go implementation blocks.
package knowledge_map

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

type block struct {
	Start, End int
	lo, hi     int
	Digest     string
	Branches   []int
	Calls      []string
	Candidates []string `json:",omitempty"`
	Dispatch   []int    `json:",omitempty"`
	pkg        string
	names      map[string]bool
	method     bool
}
type graph map[string]*block

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func (g graph) add(file string, data []byte) error {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, data, 0)
	if err != nil {
		return err
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Name.Name == "init" {
			continue
		}
		id := file + "#" + fn.Name.Name
		if fn.Recv != nil {
			typ := fn.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			pos, end := set.Position(typ.Pos()).Offset, set.Position(typ.End()).Offset
			id += "@" + string(data[pos:end])
		}
		if _, exists := g[id]; exists {
			return fmt.Errorf("duplicate Go symbol %s", id)
		}
		a, z := set.Position(fn.Pos()), set.Position(fn.End())
		b := &block{lo: a.Offset, hi: z.Offset, method: fn.Recv != nil, Start: a.Line, End: z.Line, pkg: path.Dir(file) + ":" + f.Name.Name, Digest: digest(data[a.Offset:z.Offset]), names: map[string]bool{}}
		selectors := map[*ast.Ident]bool{}
		inspect(fn, set, b, selectors)
		g[id] = b
	}
	return nil
}

func (g graph) link() {
	index := map[string][]string{}
	for id, b := range g {
		_, name, _ := strings.Cut(id, "#")
		name, _, _ = strings.Cut(name, "@")
		if b.method {
			name = "." + name
		}
		key := b.pkg + "#" + name
		index[key] = append(index[key], id)
	}
	for _, b := range g {
		for name := range b.names {
			b.Calls = append(b.Calls, index[b.pkg+"#"+name]...)
		}
		sort.Strings(b.Calls)
	}
}

func readGraph(dir string) (graph, error) {
	if !fs.ValidPath(dir) {
		return nil, fmt.Errorf("source must be repository-relative")
	}
	g := graph{}
	sources := map[string][]byte{}
	err := fs.WalkDir(os.DirFS("."), dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return skip(d.Name())
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sources[p] = data
		return g.add(p, data)
	})
	if err != nil {
		return nil, err
	}
	mod, err := os.ReadFile("go.mod")
	if os.IsNotExist(err) {
		g.link()
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	return g, g.resolve(mod, sources)
}

func skip(name string) error {
	switch name {
	case ".git", "vendor", "node_modules", "testdata":
		return fs.SkipDir
	}
	return nil
}

// Reachability includes callbacks passed as values, e.g. Subtotal(CountsForThreshold).
func (g graph) reach(entry string) []string {
	return g.walk(entry, true)
}

func (g graph) walk(entry string, includeCandidates bool) []string {
	seen := map[string]bool{entry: true}
	q := []string{entry}
	for i := 0; i < len(q); i++ {
		edges := g[q[i]].Calls
		if includeCandidates {
			edges = g[q[i]].impactTargets()
		}
		for _, v := range edges {
			if !seen[v] {
				q = append(q, v)
				seen[v] = true
			}
		}
	}
	return q
}

func inspect(fn *ast.FuncDecl, set *token.FileSet, b *block, selectors map[*ast.Ident]bool) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			selectors[x.Sel] = true
			b.names["."+x.Sel.Name] = true
		case *ast.Ident:
			if selectors[x] {
				return true
			}
			if x.Obj == nil || x.Obj.Kind == ast.Fun {
				b.names[x.Name] = true
			}
		case *ast.IfStmt, *ast.CaseClause, *ast.RangeStmt, *ast.ForStmt:
			b.Branches = append(b.Branches, set.Position(n.Pos()).Line)
		}
		return true
	})
}
