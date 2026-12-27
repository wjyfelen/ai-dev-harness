// Command deletion identifies removed Go declarations and executable structure.
// It parses historical blobs supplied on stdin and never builds the target code.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
)

type change struct{ Path, Old, New string }
type finding struct {
	Path, Kind, Symbol string
	Line               int
}
type structure struct {
	Line  int
	Nodes map[string]int
}

func snapshot(src string) (map[string]structure, error) {
	out := map[string]structure{}
	if src == "" {
		return out, nil
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "", src, 0)
	if err != nil {
		return nil, err
	}
	text := func(n ast.Node) string { return src[set.Position(n.Pos()).Offset:set.Position(n.End()).Offset] }
	for _, decl := range file.Decls {
		name := ""
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name = d.Name.Name
			if d.Recv != nil {
				if len(d.Recv.List) != 1 {
					return nil, fmt.Errorf("invalid receiver")
				}
				name += "@" + strings.TrimPrefix(text(d.Recv.List[0].Type), "*")
			}
		case *ast.GenDecl:
			name = "declarations"
		}
		s, ok := out[name]
		if !ok {
			s = structure{set.Position(decl.Pos()).Line, map[string]int{}}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if n == nil {
				return true
			}
			key := fmt.Sprintf("%T", n)
			switch x := n.(type) {
			case *ast.Ident:
				key += ":" + x.Name
			case *ast.BasicLit:
				key += ":" + x.Kind.String()
				if x.Kind == token.STRING || x.Kind == token.CHAR {
					key += ":" + x.Value
				}
			case *ast.BinaryExpr:
				key += ":" + x.Op.String()
			case *ast.UnaryExpr:
				key += ":" + x.Op.String()
			case *ast.CallExpr:
				key += ":" + text(x.Fun)
			}
			s.Nodes[key]++
			return true
		})
		out[name] = s
	}
	return out, nil
}

func scan(c change) []finding {
	a, err := snapshot(c.Old)
	b, err2 := snapshot(c.New)
	if err != nil || err2 != nil {
		return []finding{{c.Path, "unreadable-go", "", 0}}
	}
	var events []finding
	for name, old := range a {
		now, ok := b[name]
		kind := ""
		if !ok {
			kind = "function-removed"
			if name == "declarations" {
				kind = "declaration-removed"
			}
		} else {
			for node, count := range old.Nodes {
				if now.Nodes[node] < count {
					kind = "structure-removed"
					break
				}
			}
		}
		if kind != "" {
			if strings.HasSuffix(c.Path, "_test.go") {
				kind = "test-" + kind
			}
			events = append(events, finding{c.Path, kind, name, old.Line})
		}
	}
	return events
}

func main() {
	var input []change
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		panic(err)
	}
	out := []finding{}
	for _, c := range input {
		out = append(out, scan(c)...)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
