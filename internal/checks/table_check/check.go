// Package table_check 是 markdown 表格列数自查：
// 表头 / 分隔行 / 每条数据行三者列数必须一致。
//
// 🔴 为什么要有：批量给表格加列时，脚本容易**只处理数据行、不处理表头**，或**按现状推列数**，
// md 渲染随之错乱；应按目标形状重建整张表。判据：**三样一起比**——只比数据行、或只比表头，都等于没查。
//
// 🔴 转义竖线 `\|` 不是列分隔符：钩子清单里 `Write\|Edit` 是**一个单元格里的内容**，数列数前先抹掉。
// 🔴 但**行内代码里的裸竖线照样算列分隔符**，别以为这里漏了个 case 去「修」它：GFM 规范就是这么定的
// ——反引号里带裸竖线的单元格只渲染出更少的 <td>，后半截内容丢失。所以 `deploy|status|restart`
// 这类必须在 md 里写成 `deploy\|status\|restart`，本门报它是**对的**。
//
// 用法：harness check table-check [目录，默认当前目录]  |  harness check table-check --describe
// 退出码：0 全对齐 / 1 有不齐 / 2 工具自己坏了（目录走不下去）
package table_check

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
const Name = "table-check"

// sepRe 是分隔行。分隔符两侧允许 Unicode 空白，这里显式补上（Go 的 `\s` 只有 ASCII）。
var sepRe = regexp.MustCompile(`^\|[\s\p{Z}\x{85}:|-]+\|$`)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "markdown 表格列数自查：表头/分隔行/数据行三者一致", Status: registry.Implemented, Run: run,
	})
}

// cols 数列分隔符（`\|` 不算）。
func cols(line string) int {
	return strings.Count(strings.ReplaceAll(line, `\|`, "\x00"), "|")
}

// headRunes 取前 88 个字符（按字符截，不按字节）。
func headRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// CheckLines 检查一个文件的全部行，问题写到 w（rel 是显示路径），返回问题数。
func CheckLines(rel string, lines []string, w io.Writer) int {
	bad := 0
	for i := 0; i+2 < len(lines); i++ {
		hdr, sep := strings.TrimSpace(lines[i]), strings.TrimSpace(lines[i+1])
		if !strings.HasPrefix(hdr, "|") || !sepRe.MatchString(sep) || cols(sep) <= 1 {
			continue
		}
		if cols(hdr) != cols(sep) {
			fmt.Fprintf(w, "🔴 %s:%d 表头 %d 列 ≠ 分隔行 %d 列\n", rel, i+1, cols(hdr), cols(sep))
			bad++
		}
		for j := i + 2; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "|"); j++ {
			row := strings.TrimSpace(lines[j])
			if cols(row) != cols(hdr) {
				fmt.Fprintf(w, "🔴 %s:%d 数据行 %d 列 ≠ 表头 %d 列\n", rel, j+1, cols(row), cols(hdr))
				fmt.Fprintf(w, "    %s\n", headRunes(row, 88))
				bad++
			}
		}
	}
	return bad
}

// Scan 扫 root 下全部 .md（跳过 .git / node_modules；不是合法 UTF-8 的文件跳过）。
func Scan(root string, w io.Writer) (int, error) {
	bad := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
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
		bad += CheckLines(rel, strings.Split(string(b), "\n"), w)
		return nil
	})
	return bad, err
}

func run(e *registry.Env) int {
	if len(e.Args) > 0 && e.Args[0] == "--describe" {
		fmt.Fprintln(e.Stdout, `{"tool":"table-check","purpose":"markdown 表格列数自查：表头/分隔行/数据行三者一致","read_only":true}`)
		return 0
	}
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	bad, err := Scan(root, e.Stdout)
	if err != nil {
		fmt.Fprintf(e.Stdout, "🔴 table-check：目录走不下去，结果不可信：%v\n", err)
		return 2
	}
	if bad == 0 {
		fmt.Fprintln(e.Stdout, "✅ table-check：全库表格列数对齐")
		return 0
	}
	fmt.Fprintf(e.Stdout, "🔴 table-check：%d 处列数不齐\n", bad)
	return 1
}
