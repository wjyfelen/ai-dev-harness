// Package author_voice_check 是「把作者视角的内容写进对外文档」的门。
//
// 判据来源：docs/writing/writing.md §16。🔴 刻意只认必然是作者视角的几种形态，不套用 §16 那条宽 grep
// （误报率一上去人就学会忽略它）。只扫对外文档：docs/**.html。
//
//	① 建设日志：`（YYYY-MM-DD 建成）`——「定 / 上线 / 查证」不算，那些回答「能不能复核」，要留
//	② 文档旁白：`以上是` / `以下是…备查` / `汇报到…为止` / `本文档是|为`
//	③ 本机绝对路径：`/Users/<名>/` 或 `/home/<名>/`
//
// 用法：harness check author-voice-check [仓根，默认 .]。退出码：0 干净 / 1 命中 / 2 工具自己坏了。
package author_voice_check

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "author-voice-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "对外 HTML 文档里不许有作者视角内容（writing.md §16）",
		Status: registry.Implemented, Run: run})
}

// rule 是一类作者视角形态（与原 grep BRE 逐条等价；字符按 rune 计，同 UTF-8 locale 下的 grep）。
type rule struct {
	name string
	re   *regexp.Regexp
}

var rules = []rule{
	{"建设日志", regexp.MustCompile(`（[0-9]{4}-[0-9]{2}-[0-9]{2} *建成）`)},
	{"文档旁白", regexp.MustCompile(`以上是|以下是[^。<]{0,14}备查|汇报到[^。<]{0,10}为止|本文档是|本文档为`)},
	{"本机绝对路径", regexp.MustCompile(`/` + `Users/[a-z][a-z0-9_-]*[a-z0-9._-]*/|/` + `home/[a-z][a-z0-9_-]*[a-z0-9._-]*/`)},
}

// Finding 是一处命中。
type Finding struct {
	File string
	Line int
	Kind string
}

// ScanFile 按「每类规则 → 每个命中行」的顺序列出一份文件的命中。
func ScanFile(rel, src string) []Finding {
	lines := strings.Split(src, "\n")
	var out []Finding
	for _, r := range rules {
		for i, l := range lines {
			if r.re.MatchString(l) {
				out = append(out, Finding{File: rel, Line: i + 1, Kind: r.name})
			}
		}
	}
	return out
}

// htmlFiles 是 <root>/docs 下全部 .html（递归，排序）；docs 不存在 → 空。
func htmlFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return fs.SkipDir
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".html") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 && e.Args[0] != "" {
		root = e.Args[0]
	}
	files, err := htmlFiles(root)
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 author-voice-check 遍历失败：%v\n", err)
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintln(e.Stdout, "✅ author-voice-check：没有 docs/*.html，跳过")
		return 0
	}
	bad := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(e.Stderr, "🔴 author-voice-check 读不了 %s：%v\n", f, err)
			return 2
		}
		rel, _ := filepath.Rel(root, f)
		for _, h := range ScanFile(filepath.ToSlash(rel), string(b)) {
			fmt.Fprintf(e.Stdout, "🔴 %s:%d  [%s]\n", h.File, h.Line, h.Kind)
			bad++
		}
	}
	if bad > 0 {
		fmt.Fprintln(e.Stdout)
		fmt.Fprintf(e.Stdout, "🔴 author-voice-check：%d 处作者视角内容。判据 writing.md §16 —— 读者拿这个信息干什么？\n", bad)
		fmt.Fprintln(e.Stdout, "   建设日期/进度台账/本机路径/文档旁白，只有作者关心。**回答「能不能复核」的日期要留。**")
		return 1
	}
	fmt.Fprintln(e.Stdout, "✅ author-voice-check：对外文档无作者视角内容")
	return 0
}
