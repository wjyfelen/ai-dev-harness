// Package frontmatter_schema_check 是知识条目 frontmatter 的结构门。
//
// 🔴 为什么要有：evidence 条目容易被写在 `evidence:` 列表之外（挂在 `updated_at:` / `owner:` 下面）。
// 消费方用 `^evidence:\n((?:\s+-\s.*\n?)+)` 取 evidence，遇到下一个顶格键就截断——掉在块外的条目被静默丢弃，
// 条目因此静默退出自动更新体系（rules/always-on.md §0.6「死知识」）。
//
// 判据（只查结构，不查内容对不对）：
//
//	① frontmatter 里 `  - ` 开头的列表项，上面最近的顶格键不是列表型键（evidence / anchors / tags / source_env / knowledge_refs）→ 报
//	② `evidence:` 键存在时，下面必须至少有一条 `  - `
//	③ `- code:` / `- human:` / `- test:` / `- prod:` / `- issue:` / `- dep:` 是 evidence 条目形态，挂在别的列表键下也报
//
// 用法：harness check frontmatter-schema-check <目录>。退出码：0 通过 / 1 命中 / 2 用法错或工具坏了。
package frontmatter_schema_check

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "frontmatter-schema-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "知识条目 frontmatter 的列表项必须挂在列表型键下",
		Status: registry.Implemented, Run: run})
}

var (
	listKeys     = map[string]bool{"evidence": true, "anchors": true, "tags": true, "source_env": true, "knowledge_refs": true}
	evidenceItem = regexp.MustCompile(`^\s+-\s*(code|human|test|prod|issue|dep)\s*:`)
	keyRe        = regexp.MustCompile(`^([a-z_][a-z0-9_]*):`)
	itemRe       = regexp.MustCompile(`^\s+-\s`)
)

// Finding 是一处结构错误。Line=0 表示整块问题（空 evidence）。
type Finding struct {
	File    string
	Line    int
	Key     string
	Snippet string
}

func head(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// frontmatter 取按 `---` 切开后的第 2 段；不以 `---` 开头或没有闭合 → ok=false。
func frontmatter(text string) (string, bool) {
	if !strings.HasPrefix(text, "---") {
		return "", false
	}
	parts := strings.Split(text, "---")
	if len(parts) < 3 {
		return "", false
	}
	return parts[1], true
}

// ScanText 判一份 md。行号口径：frontmatter 按 `---` 切出后的第 1 段从 2 起算
// （首行是 `---` 之后的空串，所以报出的行号比文件实际行号大 1——原实现如此，保持一致）。
func ScanText(rel, text string) []Finding {
	fm, ok := frontmatter(text)
	if !ok {
		return nil
	}
	var out []Finding
	curKey, sawEvidence, evidenceItems := "", false, 0
	for i, line := range strings.Split(fm, "\n") {
		if m := keyRe.FindStringSubmatch(line); m != nil {
			curKey = m[1]
			sawEvidence = sawEvidence || curKey == "evidence"
			continue
		}
		if !itemRe.MatchString(line) {
			continue
		}
		if curKey == "evidence" {
			evidenceItems++
		}
		if key, bad := itemProblem(curKey, line); bad {
			out = append(out, Finding{rel, i + 2, key, head(strings.TrimSpace(line), 70)})
		}
	}
	if sawEvidence && evidenceItems == 0 {
		out = append(out, Finding{rel, 0, "evidence", "(evidence: 键下一条都没有)"})
	}
	return out
}

// itemProblem 判一条列表项挂得对不对：挂在非列表键下 → 报该键；evidence 形态挂在别的列表键下 → 报「应为 evidence」。
// frontmatter 开头还没有任何键时不报（原实现如此）。
func itemProblem(curKey, line string) (string, bool) {
	switch {
	case curKey != "" && !listKeys[curKey]:
		return curKey, true
	case listKeys[curKey] && curKey != "evidence" && evidenceItem.MatchString(line):
		return curKey + "（应为 evidence）", true
	default:
		return "", false
	}
}

// Scan 遍历 root 下全部 .md（跳过 .git / node_modules；读不了或不是 UTF-8 的跳过）。
func Scan(root string) ([]Finding, error) {
	var out []Finding
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil || !utf8.Valid(b) {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, ScanText(filepath.ToSlash(rel), string(b))...)
		return nil
	})
	return out, err
}

func report(w io.Writer, bad []Finding) {
	fmt.Fprintln(w, "🔴 frontmatter 里有列表项挂在非列表型键下 —— 解析器会静默丢弃它们：")
	fmt.Fprintln(w)
	for _, b := range bad {
		where := b.File
		if b.Line > 0 {
			where = fmt.Sprintf("%s:%d", b.File, b.Line)
		}
		fmt.Fprintf(w, "  %s\n", where)
		fmt.Fprintf(w, "      挂在 `%s:` 下：%s\n", b.Key, b.Snippet)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "为什么这是错的：evidence 的消费方用同一条正则")
	fmt.Fprintln(w, `  ^evidence:\n((?:\s+-\s.*\n?)+)`)
	fmt.Fprintln(w, "取 evidence，遇到下一个顶格键就截断。掉在块外的条目不会报错，只会被丢掉 ——")
	fmt.Fprintln(w, "条目因此静默退出自动更新体系（rules/always-on.md §0.6「死知识」）。")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "怎么改：把这些 `  - ` 行挪到它应该属于的列表型键下面")
	fmt.Fprintln(w, "（evidence / anchors / tags / source_env / knowledge_refs），顺序不重要，位置重要。")
}

func run(e *registry.Env) int {
	if len(e.Args) != 1 {
		fmt.Fprintln(e.Stdout, "用法：harness check frontmatter-schema-check <目录>")
		return 2
	}
	if fi, err := os.Stat(e.Args[0]); err != nil || !fi.IsDir() {
		fmt.Fprintf(e.Stdout, "用法：第一个参数要是目录，收到：%s\n", e.Args[0])
		return 2
	}
	bad, err := Scan(e.Args[0])
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 frontmatter-schema-check 遍历失败：%v\n", err)
		return 2
	}
	if len(bad) > 0 {
		report(e.Stdout, bad)
		return 1
	}
	fmt.Fprintln(e.Stdout, "✅ frontmatter-schema-check：所有列表项都挂在列表型键下")
	return 0
}
