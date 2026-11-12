package perf_selfcheck_guard

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 纯函数。RE2 没有 lookbehind：`(?<!strings)` / `(?<!bytes)` /
// `(?<!scanner)` / `(?<!strings\.)` 改成「命中位置之前的文本（不分大小写）不以这些词结尾」的显式判断，
// 对照测试见 TestLookbehindRewrite。

// perfPattern 是一类「需要性能自查」的新增行。
type perfPattern struct {
	kind  string
	match func(string) bool
}

func reMatch(re *regexp.Regexp) func(string) bool { return re.MatchString }

var (
	chainDirectRe = regexp.MustCompile(`(?i)\.(?:Raw|Exec|Query|QueryRow|ExecContext|QueryContext|QueryRowContext)\s*\(`)
	chainGormRe   = regexp.MustCompile(`(?i)\.(?:Where|Joins|Preload|Unscoped|Attrs|Assign|Omit|Pluck|Scopes|AutoMigrate|Session|Having|GroupBy|Distinct|Count|Find|First|Last|Create|Update|Delete|Model|Table|Select|Order|Limit|Offset|Save|Take|Apply)\s*\(`)
	chainScanRe   = regexp.MustCompile(`(?i)\.Scan\s*\(`)
)

// notPrecededBy 判 re 在 s 里有没有一处命中，其前文（不分大小写）不以 bad 里任一词结尾。
func notPrecededBy(re *regexp.Regexp, s string, bad ...string) bool {
	for _, loc := range re.FindAllStringIndex(s, -1) {
		before := strings.ToLower(s[:loc[0]])
		ok := true
		for _, b := range bad {
			if strings.HasSuffix(before, b) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// chainCall 是「DB·链式调用」：排除 strings/bytes.Count、scanner.Scan（同名不同物）。
func chainCall(s string) bool {
	return chainDirectRe.MatchString(s) || notPrecededBy(chainGormRe, s, "strings", "bytes") || notPrecededBy(chainScanRe, s, "scanner")
}

// perfPatterns 🔴 顺序敏感：先具体后宽泛，第一个命中的决定分类标签（标签错会让 deny 文案指错方向）。
var perfPatterns = []perfPattern{
	{"外呼", reMatch(regexp.MustCompile(`\b(?:\w*[Cc]lient|requests|resty)\.(?:Get|Post|Put|Delete|Do)\s*\(|\bhttp\.(?:Get|Post|NewRequest)\s*\(`))},
	{"DB·SQL 构造", reMatch(regexp.MustCompile(`\bsquirrel\.(?:Select|Insert|Update|Delete)\s*\(`))},
	{"DB·squirrel 联表", reMatch(regexp.MustCompile(`\.(?:From|Into|LeftJoin|RightJoin|InnerJoin|CrossJoin|JoinClause)\s*\(`))},
	{"DB·裸 SQL", reMatch(regexp.MustCompile("(?i)\\b(?:SELECT\\s+[\\w*`(]|INSERT\\s+INTO|UPDATE\\s+\\w+\\s+SET|DELETE\\s+FROM)"))},
	{"DB·SQL 片段", reMatch(regexp.MustCompile(`(?i)\b(?:LEFT|RIGHT|INNER|OUTER|CROSS)\s+JOIN\b|\bFORCE\s+INDEX\b|\bON\s+DUPLICATE\s+KEY\b|\bGROUP\s+BY\b|\bORDER\s+BY\b`))},
	{"DB·链式调用", chainCall},
	{"DB·执行", reMatch(regexp.MustCompile(`\.(?:Select|Get|Exec|Query)(?:Context)?\s*\(\s*ctx`))},
	{"DB·DAO 调用", reMatch(regexp.MustCompile(`\b(?:Query|Select|Insert|Update|Delete|Count)[A-Z]\w*\s*\(`))},
}

// Hit 是 diff 新增行里的一处命中。
type Hit struct {
	File, Kind, Text string
	Line             int
}

func head(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

var hunkStartRe = regexp.MustCompile(`\+(\d+)`)

// hitScanner 是 PerfHitsOfDiff 的逐行状态。
type hitScanner struct {
	file   string
	lineNo int
	out    []Hit
}

func (h *hitScanner) line(raw string) {
	if h.header(raw) || !h.relevant(raw) {
		return
	}
	h.lineNo++
	if strings.HasPrefix(raw, "+") {
		h.added(raw[1:])
	}
}

// header 处理文件头与 hunk 头；是头行 → true。
func (h *hitScanner) header(raw string) bool {
	if strings.HasPrefix(raw, "+++ b/") {
		h.file, h.lineNo = raw[6:], 0
		return true
	}
	if !strings.HasPrefix(raw, "@@") {
		return false
	}
	h.lineNo = 0
	if m := hunkStartRe.FindStringSubmatch(raw); m != nil {
		n, _ := strconv.Atoi(m[1])
		h.lineNo = n - 1
	}
	return true
}

func (h *hitScanner) isSQL() bool { return strings.HasSuffix(h.file, ".sql") }

func (h *hitScanner) isGo() bool {
	return strings.HasSuffix(h.file, ".go") && !strings.HasSuffix(h.file, "_test.go")
}

// relevant：在非测试 Go / .sql 文件里、且不是删除行。
func (h *hitScanner) relevant(raw string) bool {
	return h.file != "" && (h.isSQL() || h.isGo()) && !strings.HasPrefix(raw, "-")
}

// added 判一条新增行。
func (h *hitScanner) added(text string) {
	bare := strings.TrimSpace(text)
	if bare == "" {
		return
	}
	if h.isSQL() {
		// .sql 文件本身 = DB 操作，行里写什么都算；SQL 注释不算。
		if !strings.HasPrefix(bare, "--") && !strings.HasPrefix(bare, "/*") && !strings.HasPrefix(bare, "#") {
			h.out = append(h.out, Hit{File: h.file, Line: h.lineNo, Kind: "DB·SQL 文件", Text: head(bare, 110)})
		}
		return
	}
	if strings.HasPrefix(bare, "//") {
		return
	}
	for _, p := range perfPatterns {
		if p.match(text) {
			h.out = append(h.out, Hit{File: h.file, Line: h.lineNo, Kind: p.kind, Text: head(bare, 110)})
			return
		}
	}
}

// PerfHitsOfDiff：git diff 输出 → 新增行里的命中；只看非测试 Go 文件与 .sql 文件。
func PerfHitsOfDiff(diff string) []Hit {
	h := &hitScanner{}
	for _, raw := range strings.Split(diff, "\n") {
		h.line(raw)
	}
	return h.out
}

// JoinHardLimit 是「超过三个表禁止 join」：单条 SQL 的 JOIN 数 ≥3（= 4 张表起）→ deny。
const JoinHardLimit = 3

var joinClauseRe = regexp.MustCompile("(?i)(\\bjoin\\b[ \\t]+[A-Za-z_`])|\\.(?:LeftJoin|RightJoin|InnerJoin|CrossJoin|JoinClause)\\s*\\(")

// countJoins 只数「join 后紧跟表名」的真关联与 squirrel 联表方法；`strings.Join` / `bytes.Join` 不算。
func countJoins(text string) int {
	n := 0
	for _, m := range joinClauseRe.FindAllStringSubmatchIndex(text, -1) {
		if m[2] >= 0 { // 第一段：前文不许是 strings. / bytes.
			before := strings.ToLower(text[:m[0]])
			if strings.HasSuffix(before, "strings.") || strings.HasSuffix(before, "bytes.") {
				continue
			}
		}
		n++
	}
	return n
}

// JoinResult 是 diff 里单条 SQL（连续新增行块）的最大 JOIN 数，及命中行。
type JoinResult struct {
	Count int
	Lines []string
}

// JoinCountOfDiff 按「连续新增行块」取最大 JOIN 数当单条 SQL 的代理（块边界 = 文件切换 / 非 + 行）。
func JoinCountOfDiff(diff string) JoinResult {
	cur, max, file := 0, 0, ""
	var lines []string
	flush := func() {
		if cur > max {
			max = cur
		}
		cur = 0
	}
	for _, raw := range strings.Split(diff, "\n") {
		if strings.HasPrefix(raw, "+++ b/") {
			file = raw[6:]
			flush()
			continue
		}
		if strings.HasPrefix(raw, "+") && !strings.HasPrefix(raw, "+++") {
			text := raw[1:]
			if n := countJoins(text); n > 0 {
				cur += n
				f := file
				if f == "" {
					f = "(unknown)"
				}
				lines = append(lines, f+"  "+head(strings.TrimSpace(text), 90))
			}
			continue
		}
		flush()
	}
	flush()
	return JoinResult{Count: max, Lines: lines}
}

var (
	tableNameRe   = regexp.MustCompile("(?i)(?:FROM|JOIN|UPDATE|INTO)\\s+`?([a-z_][a-z0-9_$]*)`?")
	gormTableRe   = regexp.MustCompile("\\.Table\\s*\\(\\s*[\"`]([a-zA-Z_][a-zA-Z0-9_$]*)[\"`]")
	sqCarrierRe   = regexp.MustCompile("\\.(?:From|Into|LeftJoin|RightJoin|InnerJoin|CrossJoin)\\s*\\(\\s*[\"`]([a-zA-Z_][a-zA-Z0-9_$]*)")
	sqDSLRe       = regexp.MustCompile("squirrel\\.(?:Insert|Update)\\s*\\(\\s*[\"`]([a-zA-Z_][a-zA-Z0-9_$]*)")
	shardSuffixRe = regexp.MustCompile(`_\d{2,4}$`)
	tableArgRe    = regexp.MustCompile("(?i)--(?:table|resource)\\s+`?([a-z_][a-z0-9_$]*)`?")
)

func logicalTable(t string) string { return shardSuffixRe.ReplaceAllString(strings.ToLower(t), "") }

func addGroups(out map[string]bool, re *regexp.Regexp, s string) {
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		if t := logicalTable(m[1]); t != "" {
			out[t] = true
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TableNamesOf 抽表名（FROM/JOIN/UPDATE/INTO、gorm `.Table("x")`、squirrel 字面量表源），分片后缀摊销为逻辑表名。
func TableNamesOf(text string) []string {
	out := map[string]bool{}
	for _, re := range []*regexp.Regexp{tableNameRe, gormTableRe, sqCarrierRe, sqDSLRe} {
		addGroups(out, re, text)
	}
	return sortedKeys(out)
}

// TablesOfCommand 是一条取数命令验证了哪些表：SQL 文本里的表 + `--table` / `--resource` 参数。
func TablesOfCommand(cmd string) []string {
	out := map[string]bool{}
	for _, t := range TableNamesOf(cmd) {
		out[t] = true
	}
	addGroups(out, tableArgRe, cmd)
	return sortedKeys(out)
}

// Run 是一次取数动作的记录。
type Run struct {
	Tool   string   `json:"tool"`
	TS     int64    `json:"ts"`
	Tables []string `json:"tables,omitempty"`
}

// UnverifiedTables 是 diff 里新 SQL 涉及、本会话却没验过的表。
func UnverifiedTables(hits []Hit, runs []Run) []string {
	validated := map[string]bool{}
	for _, r := range runs {
		for _, t := range r.Tables {
			validated[strings.ToLower(t)] = true
		}
	}
	need := map[string]bool{}
	for _, h := range hits {
		for _, t := range TableNamesOf(h.Text) {
			if !validated[t] {
				need[t] = true
			}
		}
	}
	return sortedKeys(need)
}

var skipReasonRe = regexp.MustCompile(`SKIP_PERF_SELFCHECK=(?:"([^"]*)"|'([^']*)'|(\S+))`)

// SkipReasonOf：没写逃生门 → ok=false；写了 → 理由（空 / `1` / `true` 返回 ""，不放行）。
func SkipReasonOf(cmd string) (reason string, ok bool) {
	m := skipReasonRe.FindStringSubmatch(cmd)
	if m == nil {
		return "", false
	}
	v := strings.TrimSpace(m[1] + m[2] + m[3])
	if v == "1" || v == "true" {
		return "", true
	}
	return v, true
}

// SyntheticDiffOfUntracked 把未跟踪文件拼成 diff 形状（`+++ b/<file>` 后每行前缀 +）；读不到的文件跳过。
func SyntheticDiffOfUntracked(files []string, read func(string) (string, bool)) string {
	var sb strings.Builder
	for _, f := range files {
		src, ok := read(f)
		if !ok {
			continue
		}
		sb.WriteString("\n+++ b/" + f + "\n")
		ls := strings.Split(src, "\n")
		for i, l := range ls {
			sb.WriteString("+" + l)
			if i < len(ls)-1 {
				sb.WriteByte('\n')
			}
		}
	}
	return sb.String()
}

// Measurer 识别「被执行的取数动作」。
type Measurer struct {
	Tools   []string         // 配置 measureTools
	toolRes []*regexp.Regexp // 没配 = nil（只认 EXPLAIN）
	Explain *regexp.Regexp
}

// NewMeasurer 由取数命令名单与 EXPLAIN 形态构造。
func NewMeasurer(tools []string, explain *regexp.Regexp) Measurer {
	m := Measurer{Tools: tools, Explain: explain}
	if len(tools) > 0 {
		q := make([]string, len(tools))
		for i, t := range tools {
			q[i] = regexp.QuoteMeta(t)
		}
		names := `(` + strings.Join(q, "|") + `)`
		m.toolRes = []*regexp.Regexp{
			// 直接执行：段首（允许环境变量前缀）的命令本身就是取数工具，可带路径与扩展名
			regexp.MustCompile(`^\s*(?:\w+=\S+\s+)*\S*\b` + names + `(?:\.\w+)?\b`),
			// 经解释器执行：第一个词是任意解释器，第二个词是带路径或带扩展名的取数工具（不点名解释器；
			// 要求路径 / 扩展名，`echo tool-a` 这类只是提到名字的不算）
			regexp.MustCompile(`^\s*(?:\w+=\S+\s+)*[\w./-]+\s+(?:[\w./~-]*/` + names + `(?:\.\w+)?|` + names + `\.\w+)\b`),
		}
	}
	return m
}

// toolOf 是一段命令里执行的取数工具名；没有 → ""。
func (m Measurer) toolOf(seg string) string {
	for _, re := range m.toolRes {
		if g := re.FindStringSubmatch(seg); g != nil {
			return firstNonEmpty(g[1:])
		}
	}
	return ""
}

func firstNonEmpty(ss []string) string {
	for _, x := range ss {
		if x != "" {
			return x
		}
	}
	return ""
}

var measureSegRe = regexp.MustCompile(`[\n;]|&&|\|\||\|`)

// Of 是一条命令里的取数动作（去重保序）：配置的取数命令名、或任何位置的 EXPLAIN。
func (m Measurer) Of(cmd string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, seg := range measureSegRe.Split(cmd, -1) {
		if name := m.toolOf(seg); name != "" {
			add(name)
		}
		if m.Explain != nil && m.Explain.MatchString(seg) {
			add("EXPLAIN")
		}
	}
	return out
}
