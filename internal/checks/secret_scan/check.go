// Package secret_scan 是「只认长得就是凭证的结构化格式」的门。
//
// 为什么不扫 password/token/secret 这类关键词：这类规范仓**天天在讨论凭证怎么取**
// （"PAT 放在某个本地配置里"、"别用正则抠 token"…），关键词扫描在这里必然是几十条误报。
// 误报率一上去，人就学会忽略它，然后整套失效。
//
// 所以判据是**高精度**：只匹配有固定前缀/长度的凭证格式。宁可漏掉自造格式的，
// 也不要制造噪声。漏掉的那部分靠「凭证一律放仓外」的纪律兜（见 docs/security/secrets.md）。
//
// 退出码：0 = 干净；1 = 命中（CI 里就是红）；2 = 工具自己坏了（读不到文件 / 走不下去目录）。
// 命中会打印文件:行号，但**不打印匹配内容** —— 打出来等于把凭证复制进 CI 日志，
// 而 CI 日志比仓库更容易被人翻。
//
// 🔴 只扫工作区，不扫 git 历史：历史里的凭证本门看不到。公开仓库时从一个全新的单一提交开始。
//
// 用法：harness check secret-scan [扫描根目录，默认当前目录]
// 豁免：扫描根下 .secret-scan-allow，每行一个「相对扫描根的文件:模式名」。
package secret_scan

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/textscan"
)

// Name 是门名。
const Name = "secret-scan"

// AllowFile 是豁免表文件名（在扫描根下；扫描时任何层级的同名文件都不扫）。
const AllowFile = ".secret-scan-allow"

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "结构化凭证格式扫描（只报位置不报内容）", Status: registry.Implemented, Run: run,
	})
}

// Pattern 是一条凭证格式。
type Pattern struct {
	Name string
	Re   *regexp.Regexp
}

// Patterns 是判据本体（POSIX ERE 写法，RE2 可直接编译）。
// 带变量占位（`$` `(` `{`）的 URL 不是凭证，所以 url-with-password / inline-db-password 把它们排除。
var Patterns = []Pattern{
	{"gitlab-pat", regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`)},
	{"anthropic-key", regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`)},
	{"openai-key", regexp.MustCompile(`sk-[A-Za-z0-9]{32,}`)},
	{"aws-akid", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"private-key-block", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"app-secret-json", regexp.MustCompile(`"app_secret"[[:space:]]*:[[:space:]]*"[A-Za-z0-9]{20,}"`)},
	{"url-with-password", regexp.MustCompile(`https?://[A-Za-z0-9_.-]+:[^@/ $({]{6,}@`)},
	{"inline-db-password", regexp.MustCompile(`(MYSQL_PWD|PGPASSWORD|MYSQL_PASSWORD)=['"][^'"$({]{4,}['"]`)},
	// IM 群机器人 webhook（Slack、飞书/Lark 等）。它是 bearer 型凭证（拿到就能往那个群发消息），
	// url-with-password 要求 `user:pass@`，webhook URL 没有 `@`，所以单列。
	{"im-bot-webhook", regexp.MustCompile(`hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]{16,}`)},
	{"im-bot-webhook", regexp.MustCompile(`open\.(feishu\.cn|larksuite\.com)/open-apis/bot/v[0-9]+/hook/[0-9a-fA-F-]{16,}`)},
	{"github-token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}`)},
	{"github-fine-grained-pat", regexp.MustCompile(`github_pat_[A-Za-z0-9_]{22,}`)},
	{"slack-token", regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{10,}`)},
	{"google-api-key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
}

// Finding 是一处命中（Allowed = 在豁免表里登记过）。
type Finding struct {
	Loc     string // 文件:行号（显示路径）
	Rel     string // 相对扫描根的文件路径
	Pattern string
	Allowed bool
}

// Scan 扫 root，按模式顺序返回命中。error = 工具自身坏了。
func Scan(root string) ([]Finding, error) {
	files, err := textscan.Load(root, textscan.Options{
		ExcludeDirs: []string{".git", "node_modules"}, ExcludeFiles: []string{AllowFile},
	})
	if err != nil {
		return nil, err
	}
	allow := loadAllow(root)
	var out []Finding
	for _, p := range Patterns {
		for _, h := range textscan.Grep(files, p.Re) {
			f := Finding{Loc: fmt.Sprintf("%s:%d", h.Path, h.Line), Rel: h.Rel, Pattern: p.Name}
			f.Allowed = allow[h.Rel+":"+p.Name] || allow[strings.TrimPrefix(h.Path, "./")+":"+p.Name]
			out = append(out, f)
		}
	}
	return out, nil
}

// loadAllow 读豁免表（整行精确匹配，同 grep -qxF）。豁免行按**相对扫描根**的路径写：
// 本地传绝对路径、CI 里传 `.`，两边行为一致。
func loadAllow(root string) map[string]bool {
	m := map[string]bool{}
	lines, err := textscan.ReadLines(textscan.Join(root, AllowFile))
	if err != nil {
		return m
	}
	for _, l := range lines {
		m[l] = true
	}
	return m
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	found, err := Scan(root)
	if err != nil {
		fmt.Fprintf(e.Stdout, "🔴 secret-scan：扫描执行失败，扫描结果不可信：%v\n", err)
		return 2
	}
	hits := 0
	for _, f := range found {
		if f.Allowed {
			fmt.Fprintf(e.Stdout, "  (已登记豁免) %s  [%s]\n", f.Loc, f.Pattern)
			continue
		}
		fmt.Fprintf(e.Stdout, "🔴 %s  命中 [%s]\n", f.Loc, f.Pattern)
		hits++
	}
	if hits > 0 {
		fmt.Fprintln(e.Stdout, "")
		fmt.Fprintf(e.Stdout, "🔴 secret-scan：%d 处疑似凭证。**上面只给位置不给内容**——自己打开看。\n", hits)
		fmt.Fprintln(e.Stdout, "   真是凭证：立刻换掉它（仓库历史里删不干净），凭证放仓外（docs/security/secrets.md）。")
		fmt.Fprintln(e.Stdout, "   确认是误报：把 '<文件>:<模式名>' 加进 .secret-scan-allow，一行一条，并在 MR 里说明理由。")
		return 1
	}
	fmt.Fprintln(e.Stdout, "✅ secret-scan：无命中（扫的是结构化凭证格式，不做关键词扫描——理由见本门包注释）")
	return 0
}
