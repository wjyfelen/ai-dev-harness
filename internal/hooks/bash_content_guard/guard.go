// Package bash_content_guard 是「shell 引号未隔离导致内容被篡改」的机械判据。
//
// 事件：PreToolUse:Bash。命中即 deny。
//
// 只查「承载内容的参数」的双引号值里有没有 ` 或 $(——不是查整条命令。
// 整条命令里的 $( 是正常的（TOKEN=$(...) 每天都在用），内容参数里的 $( 和 ` 会被 shell 先执行，
// 写进去的就不是原文。判据：heredoc 一律放行（它本身就是正解）；单引号值放行（shell 不插值）。
package bash_content_guard

import (
	"context"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "bash-content-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

// contentFlags 是承载内容的参数；-m 只在 git commit / git tag 语境下算。
var contentFlags = []string{"--content", "--body", "--description", "--text", "--title", "--message", "--comment"}

var (
	dashMContext = regexp.MustCompile(`\bgit\s+(commit|tag)\b`)
	heredocRe    = regexp.MustCompile(`<<-?\s*'?[A-Za-z_][A-Za-z0-9_]*'?`)
	backtickRe   = regexp.MustCompile("(^|[^\\\\])`")
	cmdSubstRe   = regexp.MustCompile(`(^|[^\\])\$\(`)
	flagRes      = buildFlagRes()
)

func buildFlagRes() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, f := range append(append([]string{}, contentFlags...), "-m") {
		out[f] = regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(f) + `(\s+|=)`)
	}
	return out
}

// Violation 是一处命中。
type Violation struct {
	Flag   string
	Bad    []string
	Sample string
}

// FindViolations 找出内容参数双引号值里的 ` 与 $(。
func FindViolations(cmd string) []Violation {
	if heredocRe.MatchString(cmd) {
		return nil
	}
	flags := append([]string{}, contentFlags...)
	if dashMContext.MatchString(cmd) {
		flags = append(flags, "-m")
	}
	var hits []Violation
	for _, flag := range flags {
		for _, loc := range flagRes[flag].FindAllStringIndex(cmd, -1) {
			if v, ok := checkValue(cmd, loc[1], flag); ok {
				hits = append(hits, v)
			}
		}
	}
	return hits
}

// readQuoted 从 i 起读一个双引号值（跳过前导空格；不是双引号开头 → ok=false）。转义符原样保留。
func readQuoted(cmd string, i int) (string, bool) {
	for i < len(cmd) && cmd[i] == ' ' {
		i++
	}
	if i >= len(cmd) || cmd[i] != '"' {
		return "", false
	}
	var val strings.Builder
	for j := i + 1; j < len(cmd); j++ {
		if cmd[j] == '"' {
			break
		}
		val.WriteByte(cmd[j])
		if cmd[j] == '\\' && j+1 < len(cmd) {
			j++
			val.WriteByte(cmd[j])
		}
	}
	return val.String(), true
}

// checkValue 判 i 起的双引号值里有没有未转义的 ` 与 $(（单引号 / 裸值不查）。
func checkValue(cmd string, i int, flag string) (Violation, bool) {
	s, ok := readQuoted(cmd, i)
	if !ok {
		return Violation{}, false
	}
	var bad []string
	if backtickRe.MatchString(s) {
		bad = append(bad, "反引号 `")
	}
	if cmdSubstRe.MatchString(s) {
		bad = append(bad, "命令替换 $(")
	}
	if len(bad) == 0 {
		return Violation{}, false
	}
	return Violation{Flag: flag, Bad: bad, Sample: head(s, 60)}, true
}

func head(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// Reason 是 deny 文案。
func Reason(hits []Violation) string {
	lines := make([]string, 0, len(hits))
	for _, h := range hits {
		lines = append(lines, "  "+h.Flag+" 的值里有 "+strings.Join(h.Bad, " 和 ")+"：「"+h.Sample+"…」")
	}
	return "🔴 内容参数里的 shell 元字符会被先执行，写进去的不是你打的字。\n\n" +
		strings.Join(lines, "\n") + "\n\n" +
		"改用 heredoc（本门禁对 heredoc 一律放行）：\n" +
		"  cat > /tmp/body.md <<'EOF'\n" +
		"  …原文，引号反引号随便写…\n" +
		"  EOF\n" +
		"  然后 --content \"@/tmp/body.md\"   或   git commit -F /tmp/body.md"
}

func run(_ context.Context, p *hookio.Payload, _ *config.Config) hookio.Result {
	if p.ToolName != "Bash" {
		return hookio.Pass()
	}
	cmd := p.Command()
	if cmd == "" {
		return hookio.Pass()
	}
	if hits := FindViolations(cmd); len(hits) > 0 {
		return hookio.Deny(Reason(hits))
	}
	return hookio.Pass()
}
