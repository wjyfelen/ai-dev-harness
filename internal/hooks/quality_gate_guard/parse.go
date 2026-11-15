package quality_gate_guard

import (
	"regexp"
	"strconv"
	"strings"
)

// 纯函数：解析与计算。

var (
	funcDeclRe = regexp.MustCompile(`^func\s*(?:\([^)]*\)\s*)?([A-Za-z0-9_]+)\s*\(`)
	funcLineRe = regexp.MustCompile(`^\s*func\s`)
	gocycloRe  = regexp.MustCompile(`^(\d+)\s+\S+\s+(\S+)\s+(\S+\.go):(\d+):\d+$`)
	duplRe     = regexp.MustCompile(`^(\S+\.go):(\d+)-(\d+): duplicate of (\S+\.go):(\d+)-(\d+)$`)
	hunkPlusRe = regexp.MustCompile(`\+(\d+)(?:,(\d+))?`)
)

// FuncNameOfSource：`func (d *Dao) QueryX(ctx ...)` / `func Foo(...)` → 裸函数名；不是声明 → ""。
// 取裸名而不是带接收者的全名：gocyclo 报 `(*Dao).QueryX`，diff 给的是源码行，两边格式对不上；
// 裸名会让「不同类型的同名方法」一起命中——超集，安全方向。
func FuncNameOfSource(line string) string {
	if m := funcDeclRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		return m[1]
	}
	return ""
}

// CycloRow 是 gocyclo 的一行。
type CycloRow struct {
	Cx   int
	Name string // 裸名
	Full string // `(*T).Method`
	File string
	Line int
}

// ParseGocycloLine：`12 pkg (*T).Method path/to/f.go:123:1` → CycloRow；杂行 → nil。
func ParseGocycloLine(line string) *CycloRow {
	m := gocycloRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return nil
	}
	cx, _ := strconv.Atoi(m[1])
	ln, _ := strconv.Atoi(m[4])
	parts := strings.Split(m[2], ".")
	return &CycloRow{Cx: cx, Name: parts[len(parts)-1], Full: m[2], File: m[3], Line: ln}
}

// Span 是 dupl 报告里的一段。
type Span struct {
	File   string
	Lo, Hi int
}

// ParseDuplLine：`a.go:10-20: duplicate of b.go:30-40` → 两段；杂行 → nil。
func ParseDuplLine(line string) []Span {
	m := duplRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return nil
	}
	n := func(s string) int { v, _ := strconv.Atoi(s); return v }
	return []Span{{m[1], n(m[2]), n(m[3])}, {m[4], n(m[5]), n(m[6])}}
}

// LineSet 是行号集合。
type LineSet map[int]bool

// ChangedLinesOfDiff：`git diff -U0` → 文件 → 改动后的行号。
func ChangedLinesOfDiff(diff string) map[string]LineSet {
	out := map[string]LineSet{}
	cur := ""
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			cur = line[6:]
			continue
		}
		if !strings.HasPrefix(line, "@@") || cur == "" {
			continue
		}
		m := hunkPlusRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		cnt := 1
		if m[2] != "" {
			cnt, _ = strconv.Atoi(m[2])
		}
		if out[cur] == nil {
			out[cur] = LineSet{}
		}
		for i := start; i < start+cnt; i++ {
			out[cur][i] = true
		}
	}
	return out
}

// DupLinesOfOutput：dupl -plumbing 输出 → 文件 → 落在重复块内的行号。
func DupLinesOfOutput(out string) map[string]LineSet {
	res := map[string]LineSet{}
	for _, line := range strings.Split(out, "\n") {
		for _, sp := range ParseDuplLine(line) {
			if res[sp.File] == nil {
				res[sp.File] = LineSet{}
			}
			for i := sp.Lo; i <= sp.Hi; i++ {
				res[sp.File][i] = true
			}
		}
	}
	return res
}

// IntersectSize 是两个行号集合的交集大小（任一为 nil → 0）。
func IntersectSize(a, b LineSet) int {
	n := 0
	for v := range a {
		if b[v] {
			n++
		}
	}
	return n
}

// SumSizes 是全部集合的大小之和。
func SumSizes(m map[string]LineSet) int {
	n := 0
	for _, s := range m {
		n += len(s)
	}
	return n
}

// CxViolation 是一条圈复杂度违规；Kind 为 "new"（新增函数超绝对门槛）或 "ratchet"（既有函数变复杂）。
type CxViolation struct {
	Name   string
	Cx     int
	BaseCx int // Kind=new 时无意义
	Kind   string
}

// CxViolations 按两个口径挑出该报的函数：碰过且 base 上没有 → 新增，按 ≤CxLimit 卡；
// 碰过且 base 上有 → 棘轮，改完不许比改之前更复杂（相等放行）；没碰过的一律不报。
func CxViolations(touched map[string]bool, baseCx, nowCx map[string]int) []CxViolation {
	var out []CxViolation
	for name, cx := range nowCx {
		if !touched[name] {
			continue
		}
		b, had := baseCx[name]
		switch {
		case !had && cx > CxLimit:
			out = append(out, CxViolation{Name: name, Cx: cx, Kind: "new"})
		case had && cx > b:
			out = append(out, CxViolation{Name: name, Cx: cx, BaseCx: b, Kind: "ratchet"})
		default:
			// 没超门槛 / 没变糟：放行
		}
	}
	return out
}

// FuncNamesOfSource 收一份 Go 源码里所有函数名（未跟踪文件在 diff 里没有 hunk，只能从源码收）。
func FuncNamesOfSource(src string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(src, "\n") {
		if !funcLineRe.MatchString(line) {
			continue
		}
		if n := FuncNameOfSource(line); n != "" {
			out[n] = true
		}
	}
	return out
}

// AllLinesOfSource 返回 1..N 的行号集合：未跟踪文件整份都算改动行。
func AllLinesOfSource(src string) LineSet {
	n := len(strings.Split(src, "\n"))
	out := make(LineSet, n)
	for i := 1; i <= n; i++ {
		out[i] = true
	}
	return out
}

// MaxByName 把 gocyclo 行按裸名取最大值（同名不同类型的方法归到一起，取 max 是保守方向）。
func MaxByName(rows []*CycloRow) map[string]int {
	out := map[string]int{}
	for _, r := range rows {
		if r.Cx > out[r.Name] {
			out[r.Name] = r.Cx
		}
	}
	return out
}

// ParseGocyclo 解析整段 gocyclo 输出（杂行丢弃）。
func ParseGocyclo(out string) []*CycloRow {
	var rows []*CycloRow
	for _, l := range strings.Split(out, "\n") {
		if r := ParseGocycloLine(l); r != nil {
			rows = append(rows, r)
		}
	}
	return rows
}
