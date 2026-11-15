package registry_check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

var (
	positiveRe = regexp.MustCompile(`@positive-control:\s*\S`)
	testFuncRe = regexp.MustCompile(`(?m)^func Test\w*\(`)
)

// checkItem 是判据 ① ② ④。
func checkItem(root string, it Item) []string {
	dir := filepath.Join(root, filepath.FromSlash(registry.PackageDir(it.Kind, it.Name)))
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return []string{it.Kind + "/" + it.Name + "：约定目录 " + registry.PackageDir(it.Kind, it.Name) + " 不存在"}
	}
	var out []string
	if it.Implemented {
		out = append(out, checkTests(dir, it)...)
	}
	if it.Implemented && it.UsesGitLab && !it.HasProbe {
		out = append(out, it.Kind+"/"+it.Name+"：访问 GitLab 却没声明阳性对照 Probe —— 默认关闭测试无法证明它真会外发")
	}
	return out
}

func checkTests(dir string, it Item) []string {
	hasTest, hasPositive := false, false
	files, _ := filepath.Glob(filepath.Join(dir, "*_test.go"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		hasTest = hasTest || testFuncRe.Match(b)
		hasPositive = hasPositive || positiveRe.Match(b)
	}
	id := it.Kind + "/" + it.Name
	switch {
	case it.TestExempt != "" && hasTest:
		return []string{id + "：已有测试却仍登记 TestExempt —— 删掉豁免（豁免会腐烂）"}
	case it.TestExempt != "":
		return nil
	case !hasTest:
		return []string{id + "：已实现但没有 _test.go（func Test…）—— 「没命中」和「没跑起来」分不开"}
	case !hasPositive:
		return []string{id + "：测试里没有带说明的 `@positive-control:` 夹具 —— 判据失效时测试照样绿"}
	}
	return nil
}

var forbiddenImports = map[string]bool{"os/exec": true, "net": true, "net/http": true, "syscall": true}

var forbiddenOS = map[string]bool{"Getenv": true, "LookupEnv": true, "Environ": true, "Setenv": true, "Unsetenv": true, "Exit": true}

// scanSources 是判据 ③ ⑦：解析 internal/{hooks,checks,tools} 下全部非测试源码。
func scanSources(root string) ([]string, error) {
	var out []string
	for _, kind := range []string{"hooks", "checks", "tools"} {
		base := filepath.Join(root, "internal", kind)
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			v, perr := scanFile(root, p, kind == "hooks")
			out = append(out, v...)
			return perr
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return out, nil
}

func scanFile(root, path string, anchor bool) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(root, path)
	rel = filepath.ToSlash(rel)
	var out []string
	for _, im := range f.Imports {
		if p, _ := strconv.Unquote(im.Path.Value); forbiddenImports[p] {
			out = append(out, rel+"：import "+p+" —— 外部命令走 config.Runner()/gitx，HTTP 走 internal/gitlab（经注入的 Transport）")
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		out = append(out, inspectNode(fset, rel, n, anchor)...)
		return true
	})
	return out, nil
}

func inspectNode(fset *token.FileSet, rel string, n ast.Node, anchor bool) []string {
	switch x := n.(type) {
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && id.Name == "os" && forbiddenOS[x.Sel.Name] {
			return []string{rel + ":" + strconv.Itoa(fset.Position(x.Pos()).Line) + "：os." + x.Sel.Name +
				" —— 环境变量走 config.Env()，退出走返回值（钩子不许自己退出进程）"}
		}
	case *ast.BasicLit:
		if anchor && x.Kind == token.STRING {
			if s, err := strconv.Unquote(x.Value); err == nil && unanchoredGitRe(s) {
				return []string{rel + ":" + strconv.Itoa(fset.Position(x.Pos()).Line) +
					"：识别 git commit/push 的正则带起始锚却不认 `VAR=x git …` 前缀 —— 补 `(?:\\w+=\\S+\\s+)*` 或用 internal/pushparse"}
			}
		}
	}
	return nil
}

var (
	gitCmdRe   = regexp.MustCompile(`git\\s\+.*(commit|push)`)
	anchoredRe = regexp.MustCompile(`\(\?:\^\|\[|\^\\s\*`)
	prefixOKRe = regexp.MustCompile(`\\w\+=|\(\?:\^\|\\s\)`)
)

// unanchoredGitRe 是判据 ⑦（原 ci/hook-cmd-anchor-check.sh）：三条同时成立才算漏洞。
func unanchoredGitRe(s string) bool {
	return gitCmdRe.MatchString(s) && anchoredRe.MatchString(s) && !prefixOKRe.MatchString(s)
}

// checkMounted 是判据 ⑤。
func checkMounted(root string, items []Item) []string {
	var blob strings.Builder
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	files = append(files, filepath.Join(root, ".gitlab-ci.yml"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			blob.Write(b)
			blob.WriteByte('\n')
		}
	}
	var out []string
	for _, it := range items {
		if it.Kind != "checks" || !it.Implemented {
			continue
		}
		re := regexp.MustCompile(`harness\s+check\s+` + regexp.QuoteMeta(it.Name) + `\b`)
		if !re.MatchString(blob.String()) {
			out = append(out, "checks/"+it.Name+"：已实现却没被任何 CI 配置调用（harness check "+it.Name+"）—— 永远不跑 = 死工具")
		}
	}
	return out
}

// checkReadmes 是判据 ⑥。有该类注册项、登记页却不存在 → 每类报一次红
// （登记页被挪走 / 改名时不许静默跳过——跳过就是本判据失明）。
func checkReadmes(root string, items []Item) []string {
	readme := map[string]string{"hooks": HooksDoc, "tools": ToolsDoc}
	var out []string
	missing := map[string]bool{}
	for _, it := range items {
		rp, ok := readme[it.Kind]
		if !ok || missing[rp] {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rp)))
		switch {
		case err != nil:
			missing[rp] = true
			out = append(out, it.Kind+"：登记页 "+rp+" 读不到（"+err.Error()+"）—— 登记判据失明")
		case !strings.Contains(string(b), it.Name):
			out = append(out, it.Kind+"/"+it.Name+"：没在 "+rp+" 登记 —— 找不到它 = 等于没有")
		}
	}
	return out
}
