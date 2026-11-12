// Package testkit 是测试基础设施（只给 _test.go 用）：外发陷阱、标准载荷、夹具仓。
//
// 外发陷阱：把一切可能外发的调用拦下并记账，不真正执行。
//   - TrapRunner：外部命令里的网络类命令（curl / wget / nc / ssh …）、git 的网络子命令
//     （fetch / ls-remote / push / pull / clone / remote update|show / submodule update …），
//     shell 字符串（sh -c）按分隔符切段逐段判
//   - TrapTransport：一切 HTTP 外发
//
// 陷阱漏报 / 误报，default-off 的「零外发」结论就不成立，所以陷阱自己有表驱动测试（nettrap_test.go）。
package testkit

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// ErrTrapped 是被陷阱拦下的调用返回的错误。
var ErrTrapped = errors.New("net-trap: blocked")

// NetLog 是外发记账（并发安全）。
type NetLog struct {
	mu      sync.Mutex
	entries []string
}

// Add 记一条（who = 发起方，通常是钩子名）。
func (l *NetLog) Add(who, what string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, who+"\t"+strings.ReplaceAll(what, "\n", `\n`))
}

// Entries 返回全部记账。
func (l *NetLog) Entries() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.entries...)
}

// Reset 清空。
func (l *NetLog) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = nil
}

// Has 判是否有 who 发起、内容含全部 subs 的记账。
func (l *NetLog) Has(who string, subs ...string) bool {
	for _, e := range l.Entries() {
		if !strings.HasPrefix(e, who+"\t") {
			continue
		}
		ok := true
		for _, s := range subs {
			ok = ok && strings.Contains(e, s)
		}
		if ok {
			return true
		}
	}
	return false
}

// TrapTransport 拦下全部 HTTP 外发并记账。
type TrapTransport struct {
	Log *NetLog
	Who string
}

// RoundTrip 记账并返回 ErrTrapped。
func (t *TrapTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.Log.Add(t.Who, "http "+req.Method+" "+req.URL.String())
	return nil, ErrTrapped
}

// TrapRunner 包一层真实 Runner：网络类命令记账并拒绝执行，其余照常执行。
// Env 非 nil 时，被执行的命令若没指定 Env 就用它（隔离开发机的 HOME / gitconfig）。
type TrapRunner struct {
	Inner sysexec.Runner
	Log   *NetLog
	Who   string
	Env   []string
}

// Run 实现 sysexec.Runner。
func (r *TrapRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if IsNetArgv(c.Path, c.Args) {
		r.Log.Add(r.Who, "exec "+c.Path+" "+strings.Join(c.Args, " "))
		return sysexec.Result{ExitCode: -1}, ErrTrapped
	}
	if c.Env == nil {
		c.Env = r.Env
	}
	inner := r.Inner
	if inner == nil {
		inner = sysexec.OS{}
	}
	return inner.Run(ctx, c)
}

var (
	netBins  = set("curl", "wget", "nc", "ncat", "netcat", "ssh", "scp", "sftp", "rsync", "ftp", "telnet", "http", "https")
	netGit   = set("fetch", "ls-remote", "push", "pull", "clone", "fetch-pack", "send-pack", "request-pull")
	shells   = set("sh", "bash", "zsh", "dash", "ksh")
	wrappers = set("env", "command", "exec", "nohup", "sudo", "time", "xargs", "timeout", "nice")
	gitVal   = set("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env")
	assignRe = regexp.MustCompile(`^\w+=`)
	durRe    = regexp.MustCompile(`^\d+[smh]?$`)
	shFlagRe = regexp.MustCompile(`^-\w*c\w*$`)
	shSplit  = regexp.MustCompile("\n|;|&&|\\|\\||\\||\\$\\(|`|\\(|\\)|\\{|\\}")
	quotes   = regexp.MustCompile(`^['"]|['"]$`)
)

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func baseOf(f string) string {
	b := filepath.Base(strings.ReplaceAll(f, `\`, "/"))
	return strings.TrimSuffix(strings.TrimSuffix(b, ".exe"), ".EXE")
}

func unq(t string) string { return quotes.ReplaceAllString(t, "") }

// IsNetArgv 判一条 argv 是不是网络调用（含 env / timeout 等包装、sh -c、git 网络子命令）。
func IsNetArgv(file string, args []string) bool {
	base, a := unwrap(baseOf(file), args)
	switch {
	case base == "":
		return false
	case netBins[base]:
		return true
	case shells[base]:
		for i, x := range a {
			if shFlagRe.MatchString(x) && i+1 < len(a) {
				return IsNetShell(a[i+1])
			}
		}
		return false
	case base == "git":
		return isNetGit(a)
	}
	return false
}

// unwrap 剥掉 env X=1 / command / timeout 5 这类包装命令。
func unwrap(base string, a []string) (string, []string) {
	for wrappers[base] && len(a) > 0 {
		k := 0
		for k < len(a) && (assignRe.MatchString(a[k]) || strings.HasPrefix(a[k], "-") || durRe.MatchString(a[k])) {
			k++
		}
		if k >= len(a) {
			return "", nil
		}
		base, a = baseOf(a[k]), a[k+1:]
	}
	return base, a
}

func isNetGit(args []string) bool {
	sub, rest := gitSub(args)
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch {
	case sub == "":
		return false
	case netGit[sub]:
		return true
	case sub == "remote":
		return set("update", "show", "prune", "set-head")[first]
	case sub == "submodule":
		return set("update", "sync", "foreach")[first]
	case sub == "archive":
		for _, x := range rest {
			if strings.HasPrefix(x, "--remote") {
				return true
			}
		}
	}
	return false
}

// gitSub 是 git 的真正子命令（跳过全局选项）。
func gitSub(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := unq(args[i])
		if gitVal[a] {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		rest := make([]string, 0, len(args)-i-1)
		for _, x := range args[i+1:] {
			rest = append(rest, unq(x))
		}
		return a, rest
	}
	return "", nil
}

// IsNetShell 判一段 shell 文本：按分隔符 / 子 shell / 命令替换切段，逐段判。
func IsNetShell(cmd string) bool {
	for _, seg := range shSplit.Split(cmd, -1) {
		toks := strings.Fields(seg)
		for len(toks) > 0 && assignRe.MatchString(toks[0]) {
			toks = toks[1:]
		}
		if len(toks) > 0 && IsNetArgv(unq(toks[0]), toks[1:]) {
			return true
		}
	}
	return false
}
