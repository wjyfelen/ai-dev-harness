package switch_default_guard

import (
	"regexp"
	"strconv"
	"strings"
)

// DefaultDel 是删掉了 `default:` 的 hunk：At/N 是该 hunk 在新文件侧的起点与行数
// （N=0 表示纯删除，位置在 At 与 At+1 之间）。
type DefaultDel struct{ At, N int }

// FileDiff 是一个文件的改动摘要。
type FileDiff struct {
	Added       map[int]bool // 新文件侧的新增 / 改动行号
	DefaultDels []DefaultDel
}

var (
	defaultLineRe = regexp.MustCompile(`^\s*default\s*:`)
	hunkRe        = regexp.MustCompile(`\+(\d+)(?:,(\d+))?`)
)

type hunk struct {
	at, n      int
	delDefault bool
}

// diffParser 是 ParseDiff 的逐行状态。
type diffParser struct {
	out  map[string]*FileDiff
	cur  string
	hunk *hunk
}

func (d *diffParser) entry(f string) *FileDiff {
	if d.out[f] == nil {
		d.out[f] = &FileDiff{Added: map[int]bool{}}
	}
	return d.out[f]
}

// ParseDiff 解析 `git diff -U0` 的输出（文件 → 改动摘要）。
func ParseDiff(diff string) map[string]*FileDiff {
	d := &diffParser{out: map[string]*FileDiff{}}
	for _, line := range strings.Split(diff, "\n") {
		d.line(line)
	}
	return d.out
}

func (d *diffParser) line(line string) {
	// 文件头只在 hunk 之外认：hunk 里一行内容恰好以 `-- ` / `++ ` 开头时不能被当成文件头
	switch {
	case strings.HasPrefix(line, "diff --git "):
		d.cur, d.hunk = "", nil
	case d.hunk == nil && strings.HasPrefix(line, "+++ "):
		d.cur = ""
		if strings.HasPrefix(line, "+++ b/") {
			d.cur = line[6:]
		}
	case d.hunk == nil && strings.HasPrefix(line, "--- "):
		// 旧文件侧的文件头，不用
	case strings.HasPrefix(line, "@@"):
		d.startHunk(line)
	default:
		d.maybeDefaultDel(line)
	}
}

// maybeDefaultDel 记下 hunk 里第一处被删掉的 `default:`。
func (d *diffParser) maybeDefaultDel(line string) {
	if d.hunk == nil || d.hunk.delDefault || !strings.HasPrefix(line, "-") || !defaultLineRe.MatchString(line[1:]) {
		return
	}
	d.hunk.delDefault = true
	e := d.entry(d.cur)
	e.DefaultDels = append(e.DefaultDels, DefaultDel{At: d.hunk.at, N: d.hunk.n})
}

func (d *diffParser) startHunk(line string) {
	m := hunkRe.FindStringSubmatch(line)
	if m == nil || d.cur == "" {
		d.hunk = nil
		return
	}
	at, _ := strconv.Atoi(m[1])
	n := 1
	if m[2] != "" {
		n, _ = strconv.Atoi(m[2])
	}
	d.hunk = &hunk{at: at, n: n}
	e := d.entry(d.cur)
	for i := at; i < at+n; i++ {
		e.Added[i] = true
	}
}

// IsTouched 判这个 switch 算不算「本次碰过」：① 结构行有新增 / 改动；② 在它范围内删了一行 `default:`。
func IsTouched(sw SwitchInfo, fd *FileDiff) bool {
	if fd == nil {
		return false
	}
	for _, l := range sw.Struct {
		if fd.Added[l] {
			return true
		}
	}
	for _, d := range fd.DefaultDels {
		if delHits(sw, d) {
			return true
		}
	}
	return false
}

// delHits：纯删除落在 switch 的两行之间；删了 default 又写了别的时，新行与 switch 有交集。
func delHits(sw SwitchInfo, d DefaultDel) bool {
	if d.N == 0 {
		return d.At >= sw.Line && d.At+1 <= sw.End
	}
	return d.At <= sw.End && d.At+d.N-1 >= sw.Line
}

// Violation 是一处违规。
type Violation struct {
	SwitchInfo
	Why string
}

// Violations 只判碰过的 switch：没有 default → 拦；default 既无语句也无注释 → 拦。
func Violations(switches []SwitchInfo, diffs map[string]*FileDiff) []Violation {
	var out []Violation
	for _, sw := range switches {
		if !IsTouched(sw, diffs[sw.File]) {
			continue
		}
		if !sw.HasDefault {
			out = append(out, Violation{SwitchInfo: sw, Why: "缺 default"})
		} else if sw.DefaultEmpty {
			v := Violation{SwitchInfo: sw, Why: "default 空着（既无语句也无注释，看不出是有意放过还是漏想）"}
			v.Line = sw.DefaultLine
			out = append(out, v)
		}
	}
	return out
}

var (
	vendorRe    = regexp.MustCompile(`(^|/)vendor/`)
	generatedRe = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)
)

// SkipFile：非 .go、_test.go、vendor/、带生成头的文件不查。
func SkipFile(rel, head string) bool {
	return !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || vendorRe.MatchString(rel) ||
		generatedRe.MatchString(head)
}
