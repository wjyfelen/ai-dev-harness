// Plan temporary Go probes. Read source on stdin and return byte spans only.
package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
)

type input struct {
	Source string
	Lines  []int
}
type point struct {
	Start, End, Line int
	Kind             string
	Literal          string
}

func plan(in input) ([]point, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "input.go", in.Source, 0)
	if err != nil {
		return nil, err
	}
	points := []point{}
	pos := func(p token.Pos) token.Position { return set.PositionFor(p, false) }
	add := func(x ast.Expr, kind, lit string) {
		a, b := pos(x.Pos()), pos(x.End())
		for _, n := range in.Lines {
			if n >= a.Line && n <= b.Line {
				points = append(points, point{a.Offset, b.Offset, a.Line, kind, lit})
				break
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.IfStmt:
			add(x.Cond, "branch", "")
		case *ast.ForStmt:
			if x.Cond != nil {
				add(x.Cond, "branch", "")
			}
		case *ast.ReturnStmt:
			for _, e := range x.Results {
				if b, ok := unparen(e).(*ast.BinaryExpr); ok && comparison(b.Op) {
					add(e, "branch", "")
				}
			}
		case *ast.BinaryExpr:
			if !comparison(x.Op) {
				break
			}
			for _, operand := range []ast.Expr{x.X, x.Y} {
				if v, ok := unparen(operand).(*ast.BasicLit); ok && v.Kind == token.INT {
					if value, err := strconv.ParseInt(v.Value, 0, 64); err == nil {
						add(v, "threshold", strconv.FormatInt(value, 10))
					} else {
						add(v, "unsupported", "")
					}
				}
			}
		}
		return true
	})
	return points, nil
}
func main() {
	var rows map[string]input
	if err := json.NewDecoder(os.Stdin).Decode(&rows); err != nil {
		panic(err)
	}
	result := map[string][]point{}
	for name, in := range rows {
		points, err := plan(in)
		if err != nil {
			panic(err)
		}
		result[name] = points
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		panic(err)
	}
}
func unparen(x ast.Expr) ast.Expr {
	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			return x
		}
		x = p.X
	}
}

func comparison(op token.Token) bool {
	switch op {
	case token.LSS, token.GTR, token.LEQ, token.GEQ, token.EQL, token.NEQ:
		return true
	}
	return false
}
