package switch_default_guard

import (
	"go/ast"
	"go/parser"
	"go/token"
)

// SwitchInfo 是一个 switch 语句的结构位置（原 hooks/switch-default-check/main.go 的 switchInfo，
// 现在在进程内用 go/ast 直接取，不再单独编译辅助二进制）。行号都是 1 起、取自工作区文件。
type SwitchInfo struct {
	File         string // 仓内相对路径
	Line         int    // switch 关键字所在行
	End          int    // 右花括号所在行
	Kind         string // switch / type switch / 无表达式 switch
	HasDefault   bool   // 有没有 default 子句
	DefaultLine  int    // default 子句所在行，无则 0
	DefaultEmpty bool   // default 子句既无语句也无注释
	Struct       []int  // 结构行：switch 头（到左花括号）+ 每个 case/default 子句头（到冒号）
}

// InspectSource 列出一份 Go 源码里每个 switch 的结构位置；解析失败返回 error（调用方跳过该文件）。
func InspectSource(name string, src []byte) ([]SwitchInfo, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var out []SwitchInfo
	ast.Inspect(file, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.SwitchStmt:
			kind := "switch"
			if s.Tag == nil {
				kind = "无表达式 switch"
			}
			out = append(out, describe(fset, file, name, kind, s.Switch, s.Body))
		case *ast.TypeSwitchStmt:
			out = append(out, describe(fset, file, name, "type switch", s.Switch, s.Body))
		default:
			// 其余节点不是 switch，继续向下遍历即可
		}
		return true
	})
	return out, nil
}

func describe(fset *token.FileSet, file *ast.File, name, kind string, kw token.Pos, body *ast.BlockStmt) SwitchInfo {
	line := func(p token.Pos) int { return fset.Position(p).Line }
	in := SwitchInfo{File: name, Line: line(kw), End: line(body.Rbrace), Kind: kind}
	in.Struct = span(line(kw), line(body.Lbrace))
	for i, st := range body.List {
		cc, ok := st.(*ast.CaseClause)
		if !ok {
			continue
		}
		in.Struct = append(in.Struct, span(line(cc.Case), line(cc.Colon))...)
		if cc.List != nil {
			continue
		}
		in.HasDefault = true
		in.DefaultLine = line(cc.Case)
		// default 子句的范围：冒号之后，到下一个子句开头（或右花括号）之前
		until := body.Rbrace
		if i+1 < len(body.List) {
			until = body.List[i+1].Pos()
		}
		in.DefaultEmpty = len(cc.Body) == 0 && !hasComment(file, cc.Colon, until)
	}
	return in
}

func hasComment(file *ast.File, from, until token.Pos) bool {
	for _, cg := range file.Comments {
		if cg.Pos() > from && cg.Pos() < until {
			return true
		}
	}
	return false
}

func span(lo, hi int) []int {
	out := make([]int, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	return out
}
