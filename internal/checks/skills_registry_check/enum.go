package skills_registry_check

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	rowRe = regexp.MustCompile(`^\|\s*\[([a-z0-9][a-z0-9-]*)\]\(`) // | [name](name/SKILL.md) | ...
	pats  = []*regexp.Regexp{
		regexp.MustCompile(`(\d+)\s*个协议\s*skill`),                 // "4 个协议 skill"
		regexp.MustCompile(`协议\s*skill</b></td><td>\s*(\d+)\s*个`), // 全景页表格单元格
		regexp.MustCompile(`现有\s*(\d+)\s*个[^。｜|]{0,8}?skill`),     // README 散文，要求「个」后不远处就出现 skill
	}
	// proseEnumRe 是枚举式写法「现有 10 个：`a`、`b`、…」（pats[2] 永远匹配不到它：「个」后紧跟冒号）。
	proseEnumRe = regexp.MustCompile(`现有\s*(\d+)\s*个\s*[：:](.*)`)
	backticked  = regexp.MustCompile("`([a-z0-9][a-z0-9-]*)`")
	coded       = regexp.MustCompile(`<code>([a-z0-9][a-z0-9-]*)</code>`)
	skillWord   = regexp.MustCompile(`(?i)skill`)
	// countCell 是 HTML 枚举行的分界：同一 <tr> 里有一个 `N 个` 计数单元格才算在枚举 skill。
	countCell = regexp.MustCompile(`</td>\s*<td[^>]*>\s*(?:&nbsp;|\s)*(\d+)\s*个`)
	trRe      = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
)

type finding struct {
	file string
	line int
	msg  string
}

// readLossy 读文件，非法 UTF-8 替换掉（同 Python 的 errors='replace'）。
func readLossy(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(b), "�"), nil
}

func globSorted(patterns ...string) []string {
	var out []string
	for _, p := range patterns {
		ms, _ := filepath.Glob(p)
		out = append(out, ms...)
	}
	sort.Strings(out)
	return out
}

func rel(repo, p string) string {
	r, err := filepath.Rel(repo, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(r)
}

// countClaims 是正文里写死的 skill 计数（顶层 *.md 与 docs/*.html），与实测不符就报；msg 是写着的那个数。
func countClaims(repo string, n int) ([]finding, error) {
	var bad []finding
	for _, f := range globSorted(filepath.Join(repo, "*.md"), filepath.Join(repo, "docs", "*.html")) {
		text, err := readLossy(f)
		if err != nil {
			return nil, err
		}
		for i, line := range strings.Split(text, "\n") {
			for _, pat := range pats {
				for _, m := range pat.FindAllStringSubmatch(line, -1) {
					if v, _ := strconv.Atoi(m[1]); v != n {
						bad = append(bad, finding{rel(repo, f), i + 1, m[1]})
					}
				}
			}
		}
	}
	return bad, nil
}

func setOf(ms [][]string) map[string]bool {
	out := map[string]bool{}
	for _, m := range ms {
		out[m[1]] = true
	}
	return out
}

// isSkillEnumeration：枚举了 ≥2 个名字，且去掉反引号片段后仍出现 skill 字样（防 `foo-skill` 自己冒充）。
// 不要求与现有名单有交集：整片过期（一个都对不上）也要被认出来。
func isSkillEnumeration(line string, listed map[string]bool) bool {
	return len(listed) >= 2 && skillWord.MatchString(backticked.ReplaceAllString(line, ""))
}

// staleMsgs 是一行枚举的「整片过期 / 缺名字」两类问题（prose 与 HTML 同一套口径）。
func staleMsgs(listed, names map[string]bool, prefix string) []string {
	var out []string
	if !intersects(listed, names) {
		out = append(out, prefix+"枚举里没有任何当前 skill（"+strings.Join(sortedKeys(listed), "、")+"），疑似整片过期")
	}
	if miss := minus(names, listed); len(miss) > 0 {
		out = append(out, prefix+"枚举里没有 "+strings.Join(miss, ", "))
	}
	return out
}

// proseRegistry 是顶层 README（英文 README.md 与中文 README.zh-CN.md）里「现有 N 个：`a`、`b`…」这种枚举式登记。
func proseRegistry(repo string, names map[string]bool) ([]finding, error) {
	var bad []finding
	for _, f := range globSorted(filepath.Join(repo, "README.md"), filepath.Join(repo, "README.zh-CN.md")) {
		text, err := readLossy(f)
		if err != nil {
			return nil, err
		}
		for i, line := range strings.Split(text, "\n") {
			m := proseEnumRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			listed := setOf(backticked.FindAllStringSubmatch(m[2], -1))
			if !isSkillEnumeration(line, listed) {
				continue
			}
			var msgs []string
			if !intersects(listed, names) {
				msgs = append(msgs, "枚举里没有任何当前 skill（"+strings.Join(sortedKeys(listed), "、")+"），疑似整片过期")
			}
			if v, _ := strconv.Atoi(m[1]); v != len(names) {
				msgs = append(msgs, "写着 "+m[1]+" 个 skill，实测 "+strconv.Itoa(len(names))+" 个")
			}
			if miss := minus(names, listed); len(miss) > 0 {
				msgs = append(msgs, "枚举里没有 "+strings.Join(miss, ", "))
			}
			for _, s := range msgs {
				bad = append(bad, finding{rel(repo, f), i + 1, s})
			}
		}
	}
	return bad, nil
}

// htmlRow 判一个 <tr>：不是 skill 枚举行 → nil。
func htmlRow(row string, names map[string]bool) []string {
	if !skillWord.MatchString(coded.ReplaceAllString(row, "")) {
		return nil
	}
	m := countCell.FindStringSubmatch(row)
	if m == nil {
		return nil
	}
	listed := setOf(coded.FindAllStringSubmatch(row, -1))
	if len(listed) < 2 {
		return nil
	}
	out := staleMsgs(listed, names, "HTML ")
	if cnt, _ := strconv.Atoi(m[1]); cnt != len(names) {
		out = append(out, "HTML 枚举写 "+m[1]+" 个，实际 "+strconv.Itoa(len(names))+" 个")
	}
	return out
}

// htmlRegistry 是 docs/*.html 里逐个列名的登记（按 <tr> 整行取，不按物理行）。
// 🔴 只数「N 个」时，改名而总数不变的行陈旧却全绿——所以按名字比。
func htmlRegistry(repo string, names map[string]bool) ([]finding, error) {
	var bad []finding
	for _, f := range globSorted(filepath.Join(repo, "docs", "*.html")) {
		text, err := readLossy(f)
		if err != nil {
			return nil, err
		}
		for _, loc := range trRe.FindAllStringSubmatchIndex(text, -1) {
			line := strings.Count(text[:loc[0]], "\n") + 1
			for _, s := range htmlRow(text[loc[2]:loc[3]], names) {
				bad = append(bad, finding{rel(repo, f), line, s})
			}
		}
	}
	return bad, nil
}
