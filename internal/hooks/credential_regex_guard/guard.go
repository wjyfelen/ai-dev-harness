// Package credential_regex_guard 是「用字符类正则从文本里截凭证」的机械判据。
//
// 事件：PreToolUse:Bash。命中即 deny（截断后的凭证跑出来的结论是假的）。
//
// 为什么是钩子：字符类正则会把凭证截短，拿残缺凭证调 API 得 401，而 401 会被误读成「凭证过期」。
//
// 判据（两条同时成立才 deny）：
//
//	① 命令里出现凭证前缀字面量紧跟字符类：`glpat-[`、`sk-[`、`xoxb-[`、`ghp_[` …
//	② 命令不是故意在扫凭证形状（secret-scan / trufflehog / gitleaks 白名单）
package credential_regex_guard

import (
	"context"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "credential-regex-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

// Prefixes 是凭证前缀。加新前缀改这里即可。
var Prefixes = []string{"glpat-", "gldt-", "ghp_", "gho_", "github_pat_", "sk-", "xoxb-", "xoxp-", "AKIA"}

var (
	scannerRe = regexp.MustCompile(`(?i)secret-scan|trufflehog|gitleaks|detect-secrets|git-secrets`)
	prefixRes = buildRes()
)

// buildRes：前缀后面紧跟字符类 / 量词的写法，就是「拿正则截凭证」。
func buildRes() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(Prefixes))
	for i, p := range Prefixes {
		out[i] = regexp.MustCompile(regexp.QuoteMeta(p) + `\s*(?:\\?\[|\\w|\\S|\\d|\.\*|\.\+|\[\^)`)
	}
	return out
}

// Judge 返回命中的前缀；空 = 放行。
func Judge(cmd string) string {
	if cmd == "" || scannerRe.MatchString(cmd) {
		return ""
	}
	for i, re := range prefixRes {
		if re.MatchString(cmd) {
			return Prefixes[i]
		}
	}
	return ""
}

// Reason 是 deny 文案。
func Reason(p string) string {
	return "🔴 用字符类正则截凭证（命中前缀 `" + p + "`）—— 截出来的是**残缺凭证**，拿去调 API 返 401，" +
		"而 401 长得和「过期/被撤」一模一样。\n" +
		"凭证里可能含字符类之外的字符，`[A-Za-z0-9_-]` 会在中途截断，「取值取错」会被误判成「凭证过期」。\n" +
		"改用环境变量（如 `$GITLAB_TOKEN`），或按键路径直读配置：\n" +
		"  jq -r '.<key>' <config.json>\n"
}

func run(_ context.Context, p *hookio.Payload, _ *config.Config) hookio.Result {
	if hit := Judge(p.Command()); hit != "" {
		return hookio.Deny(Reason(hit))
	}
	return hookio.Pass()
}
