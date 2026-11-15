// Package diagram_check 是「链路与状态机文档必须配图」的门。
//
// 判据是文件名不是 frontmatter 的 type 字段（type 会漂，文件名稳）：flow-*.md = 调用链路，state-*.md = 状态流转，
// 必须含 ```mermaid 块。范围：<根>/$HARNESS_DIAGRAM_DIR（默认 docs）；路径里带 /candidate/、/drafts/、/personal/ 的跳过。
//
// 用法：harness check diagram-check [扫描根，默认 .]。退出码：0 全通 / 1 有该配图而没配的 / 2 工具自己坏了。
package diagram_check

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "diagram-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "flow-*.md / state-*.md 必须带 mermaid 图",
		Status: registry.Implemented, Run: run})
}

var skipParts = []string{"/candidate/", "/drafts/", "/personal/"}

func isDiagramDoc(name string) bool {
	return strings.HasSuffix(name, ".md") && (strings.HasPrefix(name, "flow-") || strings.HasPrefix(name, "state-"))
}

// Docs 列出 <root>/<dir> 下该配图的文档（排序、已剔除草稿区与个人区）；目录不存在 → 空。
func Docs(root, dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return fs.SkipDir
			}
			return err
		}
		if d.Type().IsRegular() && isDiagramDoc(d.Name()) {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	kept := out[:0]
	for _, p := range out {
		slash := filepath.ToSlash(p)
		skip := false
		for _, s := range skipParts {
			skip = skip || strings.Contains(slash, s)
		}
		if !skip {
			kept = append(kept, p)
		}
	}
	return kept, err
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 && e.Args[0] != "" {
		root = e.Args[0]
	}
	dir := "docs"
	if e.Config != nil && e.Config.Env("HARNESS_DIAGRAM_DIR") != "" {
		dir = e.Config.Env("HARNESS_DIAGRAM_DIR")
	}
	docs, err := Docs(root, dir)
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 diagram-check 遍历失败：%v\n", err)
		return 2
	}
	bad := 0
	for _, p := range docs {
		b, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintf(e.Stderr, "🔴 diagram-check 读不了 %s：%v\n", p, err)
			return 2
		}
		if !bytes.Contains(b, []byte("```mermaid")) {
			rel, _ := filepath.Rel(root, p)
			fmt.Fprintf(e.Stdout, "🔴 %s 没有 mermaid 图\n", filepath.ToSlash(rel))
			bad++
		}
	}
	fmt.Fprintln(e.Stdout)
	fmt.Fprintf(e.Stdout, "diagram-check：查了 %d 篇 %s/ 下的链路/状态机文档，缺图 %d 篇\n", len(docs), dir, bad)
	if bad == 0 {
		return 0
	}
	fmt.Fprintln(e.Stdout, "   链路写成纯文字，读的人要在脑子里重建调用顺序和分支——那正是最容易重建错的部分。")
	fmt.Fprintln(e.Stdout, "   补一个 ```mermaid 块：调用链用 sequenceDiagram，状态流转用 stateDiagram-v2，分支用 flowchart。")
	return 1
}
