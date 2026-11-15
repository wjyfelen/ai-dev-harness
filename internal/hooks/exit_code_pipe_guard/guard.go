// Package exit_code_pipe_guard 是「读退出码时接了管道」的机械判据。
//
// 事件：PreToolUse:Bash。命中即 deny。
//
// 治的问题：`cmd | tail -3; echo $?` 里的 `$?` 是 **tail 的退出码**，不是 cmd 的。
// 于是「命令失败了」被读成「命令成功了」——两种状态在输出上长得一模一样，光看输出发现不了。
//
// 判据（任一命中即拦；宁可窄）：
//
//	A 同一行里先有真管道（`|`，排除 `||` 与 `|&`）后读 `$?`（echo/printf … $? / x=$? / [ $?）
//	B 同一行里 `$?` 之前紧挨着一条 echo/printf —— 那 `$?` 是那条 echo 的码
//
// 共同豁免：命令里出现 pipefail / PIPESTATUS → 放行；heredoc 正文不参与判定（起始行仍要查）。
package exit_code_pipe_guard

import (
	"context"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "exit-code-pipe-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var (
	pipeRe       = regexp.MustCompile(`(^|[^|&])\|([^|]|$)`)
	readRCRe     = regexp.MustCompile(`(echo|printf)[^;|&\n]*\$\?|\b[A-Za-z_][A-Za-z0-9_]*=\$\?|\[\s*"?\$\?`)
	safeRe       = regexp.MustCompile(`pipefail|PIPESTATUS`)
	echoThenRCRe = regexp.MustCompile(`\b(echo|printf)\b[^;|&\n]*;\s*(echo|printf)[^;|&\n]*\$\?`)
	heredocRe    = regexp.MustCompile(`<<-?\s*(?:'([A-Za-z_][A-Za-z0-9_]*)'|"([A-Za-z_][A-Za-z0-9_]*)"|([A-Za-z_][A-Za-z0-9_]*))`)
)

// Hit 是一次命中。Shape 为 "pipe"（形态 A）或 "echo-between"（形态 B）。
type Hit struct {
	Shape   string
	Snippet string
}

// StripHeredocs 剥掉 heredoc 的**正文**（数据不是命令）；起始行本身保留（`cmd <<EOF | tail; echo $?` 是真命中）。
func StripHeredocs(cmd string) string {
	var out []string
	tag := ""
	in := false
	for _, line := range strings.Split(cmd, "\n") {
		if in {
			if strings.TrimLeft(line, "\t ") == tag { // 结束行：只有标签（允许 <<- 的前导 tab）
				in = false
			}
			continue
		}
		out = append(out, line)
		if m := heredocRe.FindStringSubmatch(line); m != nil {
			tag, in = m[1]+m[2]+m[3], true
		}
	}
	return strings.Join(out, "\n")
}

// Verdict 判一条命令；nil = 放行。
func Verdict(raw string) *Hit {
	if raw == "" {
		return nil
	}
	cmd := StripHeredocs(raw)
	if strings.TrimSpace(cmd) == "" || safeRe.MatchString(cmd) {
		return nil
	}
	for _, line := range strings.Split(cmd, "\n") {
		if loc := pipeRe.FindStringIndex(line); loc != nil && readRCRe.MatchString(line[loc[0]:]) {
			return &Hit{Shape: "pipe", Snippet: snippet(line)}
		}
		if echoThenRCRe.MatchString(line) {
			return &Hit{Shape: "echo-between", Snippet: snippet(line)}
		}
	}
	return nil
}

// snippet 取去空白后的前 110 个字符（按 rune 截）。
func snippet(line string) string {
	r := []rune(strings.TrimSpace(line))
	if len(r) > 110 {
		r = r[:110]
	}
	return string(r)
}

// Reason 是 deny 文案。
func Reason(h *Hit) string {
	head := "🔴 **管道后面的 `$?` 是管道末段命令的退出码**，不是你想读的那个命令的。\n"
	if h.Shape != "pipe" {
		head = "🔴 **这个 `$?` 读到的是前面那条 `echo` 的退出码**（echo 几乎永远成功），\n" +
			"  不是你想读的那个命令的。\n"
	}
	return head +
		"  命中：" + h.Snippet + "\n" +
		"  后果：命令失败被读成成功，而两种状态的**输出长得一模一样**，光看输出发现不了。\n" +
		"  改成下面任一种：\n" +
		"    out=$(cmd 2>&1); rc=$?          # 先拿码，再处理输出（最常用）\n" +
		"    cmd | tail -3; rc=${PIPESTATUS[0]}\n" +
		"    set -o pipefail                 # 管道码 = 第一个失败的命令"
}

func run(_ context.Context, p *hookio.Payload, _ *config.Config) hookio.Result {
	if h := Verdict(p.Command()); h != nil {
		return hookio.Deny(Reason(h))
	}
	return hookio.Pass()
}
