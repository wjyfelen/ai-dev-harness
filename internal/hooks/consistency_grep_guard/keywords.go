package consistency_grep_guard

import (
	"regexp"
	"strconv"
	"strings"
)

// verdictWords 是结论词：固定小表，被删 = 结论变了。
var verdictWords = []string{
	"待拍板", "待确认", "暂定", "本期不做", "不在本次范围", "已知缺陷",
	"TODO", "FIXME", "Deprecated", "待补", "待定",
}

// contextualWords 是泛词：只在「测试骨架写法」这种明确上下文里才算结论词。
// probe 是抽取用的探测词，patterns 是 grep 时真正用的固定串（-F 逐字匹配）。
var contextualWords = []struct {
	probe    string
	patterns []string
}{
	{"skip", []string{".skip(", "it.skip", "test.skip", "describe.skip", "t.Skip(", "XXX"}},
}

const maxKeywords = 12

var (
	quotedLitRe = regexp.MustCompile("[\"'`]([^\"'`\\n]{4,40})[\"'`]")
	commonLitRe = regexp.MustCompile(`^(0+|1|00|000|100|200|404|500)$`)
	yearLikeRe  = regexp.MustCompile(`^\d{4}$`)
	nonWordRe   = regexp.MustCompile(`^[\s\W_]+$`)
	dateRe      = regexp.MustCompile(`\d{4}[-/]\d{1,2}[-/]\d{1,2}`)
)

// Keyword 是一个反向 grep 的关键词。LocalOnly = 只扫当前仓（字面量含义是仓内局部的）。
type Keyword struct {
	KW        string
	Why       string
	LocalOnly bool
}

// kwSet 是保序的关键词表（重复 set 改值不改位置）。
type kwSet struct {
	list []Keyword
	idx  map[string]int
}

func (s *kwSet) set(kw, why string, local bool) {
	if i, ok := s.idx[kw]; ok {
		s.list[i].Why = why
		s.list[i].LocalOnly = s.list[i].LocalOnly || local
		return
	}
	s.idx[kw] = len(s.list)
	s.list = append(s.list, Keyword{KW: kw, Why: why, LocalOnly: local})
}

func anyContains(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func splitDiff(diff string) (minus, plus []string) {
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+++"):
		case strings.HasPrefix(line, "-"):
			minus = append(minus, line[1:])
		case strings.HasPrefix(line, "+"):
			plus = append(plus, line[1:])
		}
	}
	return minus, plus
}

// KeywordsFromDiff 从 diff 抽关键词：结论词（被删的）+ 旧常量值（- 有 + 没有的字面量），保序。
func KeywordsFromDiff(diff string) []Keyword {
	minus, plus := splitDiff(diff)
	plusText := strings.Join(plus, "\n")
	found := &kwSet{idx: map[string]int{}}
	for _, w := range verdictWords {
		if anyContains(minus, w) && !strings.Contains(plusText, w) {
			found.set(w, "结论词（本次删掉了，别处还这么写就是过期）", false)
		}
	}
	contextual(found, minus, plusText)
	for _, v := range literals(minus) {
		if strings.Contains(plusText, v) || ignorableLiteral(v) {
			continue
		}
		found.set(v, "旧常量值（本次改掉了）", true)
		if len(found.list) >= maxKeywords {
			break
		}
	}
	return found.list
}

// contextual：泛词的探测词出现在被删行里，就把它的「明确上下文写法」逐个作为关键词（不拿探测词本身去 grep）。
func contextual(found *kwSet, minus []string, plusText string) {
	for _, cw := range contextualWords {
		if !anyContains(minus, cw.probe) {
			continue
		}
		for _, pat := range cw.patterns {
			if strings.Contains(plusText, pat) || !anyContains(minus, pat) {
				continue
			}
			found.set(pat, "结论词上下文（本次删掉了 "+pat+"，别处还留着就是过期）", false)
		}
	}
}

// literals 是 `-` 行里的字面量（保序去重）：数字 ≥2 位（≤9 位）与带引号字符串（4~40 字符）。
func literals(minus []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, l := range minus {
		for _, n := range Numbers(l) {
			add(n)
		}
		for _, m := range quotedLitRe.FindAllStringSubmatch(l, -1) {
			add(m[1])
		}
	}
	return out
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isWordOrDot(b byte) bool {
	return b == '_' || b == '.' || isDigit(b) || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// Numbers 等价于正则 `(?<![\w.])(\d{2,9})(?![\w.])`（RE2 无断言，显式扫描）：
// 一段极长的数字串里任何子串都被前后的数字挡掉，所以等价于「整段数字串长 2~9、前后都不是 [\w.]」。
func Numbers(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if !isDigit(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && isDigit(s[j]) {
			j++
		}
		if n := j - i; n >= 2 && n <= 9 && standalone(s, i, j) {
			out = append(out, s[i:j])
		}
		i = j
	}
	return out
}

// standalone：s[i:j] 前后都不是 [\w.]。
func standalone(s string, i, j int) bool {
	return (i == 0 || !isWordOrDot(s[i-1])) && (j == len(s) || !isWordOrDot(s[j]))
}

func ignorableLiteral(v string) bool {
	if commonLitRe.MatchString(v) || nonWordRe.MatchString(v) {
		return true
	}
	if yearLikeRe.MatchString(v) {
		y, _ := strconv.Atoi(v)
		return y >= 1900 && y <= 2100
	}
	return false
}

// IsOnlyInsideDate：这一行里该数字是不是只出现在 yyyy-mm-dd / yyyy/mm/dd 这类日期里。
func IsOnlyInsideDate(line, kw string) bool {
	dates := dateRe.FindAllString(line, -1)
	if len(dates) == 0 {
		return false
	}
	stripped := line
	for _, d := range dates {
		stripped = strings.ReplaceAll(stripped, d, "")
	}
	re, err := regexp.Compile(`(^|[^0-9])` + regexp.QuoteMeta(kw) + `([^0-9]|$)`)
	if err != nil {
		return false
	}
	return !re.MatchString(stripped)
}
