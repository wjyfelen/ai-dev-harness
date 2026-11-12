// Package mockey_gcflags_guard 是「裸 go test 跑 mockey 用例 = 打桩失效 = 假失败」的机械判据。
//
// 事件：PreToolUse:Bash。命中即 deny（结果不可信的命令不该跑）。
//
// 判据：命令边界锚定的 `go test`（形态来自配置 testCommandPattern；没配 = 本钩子关闭），
// 且命令里没有 -gcflags，且 cwd 所在仓是 mockey 仓。认 mockey 仓三条任一：
//
//	① 从 cwd 向上找到的 go.mod 里依赖了 github.com/bytedance/mockey（自动，零配置）
//	② 仓名在配置 mockeyRepos 里、且出现在 cwd 或命令里
//	③ 配了 git 时，cwd 的 git remote 仓名在 mockeyRepos 里（worktree 目录不含仓名时兜底）
package mockey_gcflags_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// Name 是钩子名。
const Name = "mockey-gcflags-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

var (
	mockeyDepRe  = regexp.MustCompile(`github\.com/bytedance/mockey\b`)
	gcflagsRe    = regexp.MustCompile(`-gcflags`)
	singleQuoted = regexp.MustCompile(`'(?:[^'\\]|\\.)*'`)
	doubleQuoted = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	remoteNameRe = regexp.MustCompile(`([^/:]+?)(?:\.git)?$`)
)

// StripQuoted 剥掉成对引号里的内容：引号内是数据不是命令（`grep "gcflags\|go test" f` 不算跑测试）。
// 只剥成对的引号，落单的引号原样留着（宁可误报也不漏报真的 go test）。
func StripQuoted(cmd string) string {
	return doubleQuoted.ReplaceAllLiteralString(singleQuoted.ReplaceAllLiteralString(cmd, "''"), `""`)
}

// UsesMockey 从 dir 向上找 go.mod（最多 8 层），看它是否依赖 mockey。找到第一个 go.mod 即定论。
func UsesMockey(dir string) bool {
	d, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for i := 0; i < 8; i++ {
		if b, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			return mockeyDepRe.Match(b)
		}
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	return false
}

// repoFromRemote 取 cwd 的 git remote 仓名；没配 git / 取不到 → ""。
func repoFromRemote(ctx context.Context, c *config.Config, dir string) string {
	git, ok := c.Need("git")
	if !ok {
		return ""
	}
	res, err := c.Runner().Run(ctx, sysexec.Cmd{Path: git, Args: []string{"-C", dir, "remote", "get-url", c.GitRemote()},
		Timeout: 2500 * time.Millisecond})
	if err != nil {
		return ""
	}
	if m := remoteNameRe.FindStringSubmatch(strings.TrimSpace(string(res.Stdout))); m != nil {
		return m[1]
	}
	return ""
}

// pathSegments 把文本按空白与 `/` 切成段：仓名按**整段相等**比，不做子串匹配（`svc` 不会命中 `svc-a`）。
func pathSegments(s string) map[string]bool {
	out := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == ' ' || r == '\t' || r == '\n' }) {
		out[f] = true
	}
	return out
}

func isMockeyRepo(ctx context.Context, c *config.Config, cwd, cmd string) bool {
	if cwd != "" && UsesMockey(cwd) {
		return true
	}
	repos := c.StringList("mockeyRepos", nil, "HARNESS_MOCKEY_REPOS")
	segs := pathSegments(cwd + " " + cmd)
	for _, r := range repos {
		if r != "" && segs[r] {
			return true
		}
	}
	if cwd == "" {
		return false
	}
	remote := repoFromRemote(ctx, c, cwd)
	for _, r := range repos {
		if remote != "" && remote == r {
			return true
		}
	}
	return false
}

// Reason 是 deny 文案。
const Reason = "🔴 mockey 仓裸 go test 的结果不可信：内联会让打桩失效，跑出来的 FAIL 是假的" +
	"，不要据此判定「存量失败」。\n" +
	"改用：go test -gcflags=\"all=-l -N\" <原参数>"

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	testRe, ok := c.NeedRegex("testCommandPattern", "HARNESS_TEST_COMMAND_PATTERN", "")
	if !ok {
		return hookio.Pass()
	}
	cmd := p.Command()
	if !testRe.MatchString(StripQuoted(cmd)) || gcflagsRe.MatchString(cmd) {
		return hookio.Pass()
	}
	if !isMockeyRepo(ctx, c, p.Cwd, cmd) {
		return hookio.Pass()
	}
	return hookio.Deny(Reason)
}
