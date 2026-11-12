// Package deny_words_check 是「不该出现在本仓的词」的门：
// 原组织名、内部系统名、内部域名……
//
// 为什么词表放仓外：词表本身就是要藏的东西——写进仓库，等于把要藏的词一次性公开。
// 所以本门只认一个**仓外**文件：环境变量 $HARNESS_DENY_WORDS_FILE 指向它，
// CI 里由**私有变量**注入（GitLab：Settings → CI/CD → Variables，类型选 File；
// GitHub：仓库 secret，workflow 里落成临时文件再把路径交给本变量）。
//
// 词表格式：一行一个正则（POSIX ERE 写法，按 RE2 编译），`#` 开头为注释，空行忽略；匹配不分大小写。
//
// 🔴 命中只报「文件:行号 + 词表第几条」，**不打印词本身、不打印命中行**：
// 打出来等于把词表抄进 CI 日志，而 CI 日志比仓库更容易被人翻。
//
// 退出码：0 = 干净，或没设 $HARNESS_DENY_WORDS_FILE（打印跳过）；1 = 命中；
// 2 = 工具自己坏了（设了变量但文件读不到、正则写错、扫描失败）。
// 用法：harness check deny-words-check [扫描根目录，默认当前目录]
package deny_words_check

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/textscan"
)

// Name 是门名。
const Name = "deny-words-check"

// EnvWordsFile 是指向仓外词表的环境变量。
const EnvWordsFile = "HARNESS_DENY_WORDS_FILE"

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "仓外词表里的词不许出现在本仓（只报位置与词表行号）", Status: registry.Implemented, Run: run,
	})
}

// Scan 用词表 words（按行）扫 root，命中行写到 w。返回 0 无命中 / 1 有命中 / 2 坏了。
// 词表逐行处理：第 n 行正则写错时，前面各行的命中已打印，再报错返回 2。
func Scan(root string, words []string, w io.Writer) int {
	files, err := textscan.Load(root, textscan.Options{ExcludeDirs: []string{".git", "node_modules"}})
	if err != nil {
		fmt.Fprintf(w, "🔴 deny-words-check：扫描执行失败，结果不可信：%v\n", err)
		return 2
	}
	hits := 0
	for i, src := range words {
		n := i + 1
		if src == "" || strings.HasPrefix(src, "#") {
			continue
		}
		re, err := regexp.Compile("(?i)" + src)
		if err != nil {
			fmt.Fprintf(w, "🔴 deny-words-check：词表第 %d 行 grep 执行失败（正则写错？），结果不可信\n", n)
			return 2
		}
		for _, h := range textscan.Grep(files, re) {
			fmt.Fprintf(w, "🔴 %s:%d  [词表第 %d 行]\n", h.Path, h.Line, n)
			hits++
		}
	}
	if hits == 0 {
		return 0
	}
	return 1
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	wf := e.Config.Env(EnvWordsFile)
	if wf == "" {
		fmt.Fprintln(e.Stdout, "⏭ deny-words-check：没设 HARNESS_DENY_WORDS_FILE（仓外词表），跳过")
		return 0
	}
	words, err := textscan.ReadLines(wf)
	if err != nil {
		fmt.Fprintln(e.Stdout, "🔴 deny-words-check：HARNESS_DENY_WORDS_FILE 指向的文件读不到——配置坏了，不能当绿")
		return 2
	}
	rc := Scan(root, words, e.Stdout)
	switch rc {
	case 1:
		fmt.Fprintln(e.Stdout, "")
		fmt.Fprintln(e.Stdout, "🔴 deny-words-check：上面的位置命中了仓外词表。只给位置不给内容——自己打开看，换成中性写法。")
	case 0:
		fmt.Fprintln(e.Stdout, "✅ deny-words-check：无命中")
	}
	return rc
}
