package commitgate

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Coverage 是一次「跑过」的覆盖区间（pkg-test-coverage-guard / go-lint-guard 的记录侧产物）。
type Coverage struct {
	Root      string `json:"root"`
	Recursive bool   `json:"recursive"`
	TS        int64  `json:"ts"` // 毫秒
}

// CoverageSpec 描述一种「跑过」的命令。
type CoverageSpec struct {
	Re      *regexp.Regexp    // 识别「被执行的」命令（行首或命令分隔符锚定）
	Verb    string            // 包参数从哪个词之后开始：go test → "test"；golangci-lint run → "run"
	Default string            // 没给包参数时的默认：go test → "."；golangci-lint → "./..."
	Skip    func(string) bool // 这一段整段不算数（如带 -run 过滤）；nil = 都算
	Norm    bool              // 根目录做 realpath（go-lint-guard 口径）
}

var (
	bareImportRe = regexp.MustCompile(`^[A-Za-z0-9_.~-]+/\S+$`)
	recursiveRe  = regexp.MustCompile(`/?\.\.\.$`)
	dotSlashRe   = regexp.MustCompile(`^[./]`)
)

// LooksLikePkgSpec：`./x` `/x` `.` 或裸导入路径（`example/...`）。
func LooksLikePkgSpec(t string) bool {
	return strings.HasPrefix(t, ".") || strings.HasPrefix(t, "/") || bareImportRe.MatchString(t)
}

// isPkgArg：`./x` `.` `/x` `x/...` 或裸导入路径。
func isPkgArg(t string) bool {
	return strings.HasPrefix(t, "./") || t == "." || strings.HasPrefix(t, "/") || strings.Contains(t, "/...") || bareImportRe.MatchString(t)
}

// takesValue：分离式取值（`-run X`、`-c path`）的旗标——但下一个词长得像包参数时不算，
// 否则 `-gcflags="all=-N -l"` 被切开后会吃掉紧跟其后的真包参数。
func takesValue(toks []string, k int) bool {
	return !strings.Contains(toks[k], "=") && k+1 < len(toks) && !strings.HasPrefix(toks[k+1], "-") && !LooksLikePkgSpec(toks[k+1])
}

// PkgSpecs 从一段命令里抽 Verb 之后的包参数。不认识的一律忽略（宁可漏记也不要记错）。
func PkgSpecs(seg, verb, def string) []string {
	toks := strings.Fields(seg)
	i := -1
	for k, t := range toks {
		if t == verb {
			i = k
			break
		}
	}
	var out []string
	for k := i + 1; k < len(toks); k++ {
		switch {
		case strings.HasPrefix(toks[k], "-"):
			if takesValue(toks, k) {
				k++
			}
		case isPkgArg(toks[k]):
			out = append(out, toks[k])
		default:
			// 不认识的参数忽略
		}
	}
	if len(out) == 0 {
		return []string{def}
	}
	return out
}

// CoverageOf 把一条命令变成若干覆盖区间（ts 由调用方填）。
func CoverageOf(sp CoverageSpec, cmd, cwd string) []Coverage {
	if sp.Re == nil || !sp.Re.MatchString(cmd) {
		return nil
	}
	var out []Coverage
	for _, seg := range Segments(cmd) {
		if !sp.Re.MatchString(strings.TrimSpace(seg)) || (sp.Skip != nil && sp.Skip(seg)) {
			continue
		}
		for _, spec := range PkgSpecs(seg, sp.Verb, sp.Default) {
			out = append(out, sp.regions(spec, cwd)...)
		}
	}
	return out
}

func (sp CoverageSpec) regions(spec, cwd string) []Coverage {
	rec := strings.HasSuffix(spec, "/...") || spec == "./..."
	bare := recursiveRe.ReplaceAllString(spec, "")
	if bare == "" {
		bare = "."
	}
	roots := []string{Resolve(cwd, bare)}
	// GOPATH 布局的仓：源码在 <repo>/src/ 下，裸导入路径两个候选都记——只有一个会真实存在。
	if !dotSlashRe.MatchString(bare) {
		roots = append(roots, Resolve(cwd, filepath.Join("src", bare)))
	}
	out := make([]Coverage, 0, len(roots))
	for _, r := range roots {
		if sp.Norm {
			r = Norm(r)
		}
		out = append(out, Coverage{Root: r, Recursive: rec})
	}
	return out
}

// IsCovered：有一次晚于该目录最后修改的运行，且根目录就是它、或递归覆盖到它。
func IsCovered(dir string, mtime float64, runs []Coverage) bool {
	for _, r := range runs {
		if float64(r.TS) >= mtime && (r.Root == dir || (r.Recursive && strings.HasPrefix(dir, r.Root+string(filepath.Separator)))) {
			return true
		}
	}
	return false
}
