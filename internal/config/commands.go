package config

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

var nonAlnum = regexp.MustCompile(`[^A-Z0-9]`)

func cmdEnvName(name string) string {
	return "HARNESS_CMD_" + nonAlnum.ReplaceAllString(strings.ToUpper(name), "_")
}

func (c *Config) commandFromFile(name string) string {
	m, ok := c.data["commands"].(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m[name].(string)
	return s
}

// Cmd 是外部可执行文件：环境变量 HARNESS_CMD_<NAME>（大写，非字母数字换 `_`）> 配置 commands.<name> > 空。
// 空串 = 该能力关闭。没有「自检模式下给裸命令名」的回落：测试自己注入。
func (c *Config) Cmd(name string) string {
	if v := c.Env(cmdEnvName(name)); v != "" {
		return c.Expand(v)
	}
	if v := c.commandFromFile(name); v != "" {
		return c.Expand(v)
	}
	return ""
}

// Need 同 Cmd，但返回 ok=false 表示能力关闭；调用方据此零输出放行。
func (c *Config) Need(name string) (string, bool) {
	v := c.Cmd(name)
	return v, v != ""
}

// ShellCmd 是整串交给 `sh -c` 的命令（通知、指标落地、能力目录查询）。
// 顺序：别名环境变量（如 HARNESS_NOTIFY_CMD）> HARNESS_CMD_<NAME> > 配置 commands.<name> > 空。
// 不做路径展开（整串是 shell 文本）。
func (c *Config) ShellCmd(name, aliasEnv string) string {
	if v := c.override(aliasEnv); v != "" {
		return v
	}
	if v := c.Env(cmdEnvName(name)); v != "" {
		return v
	}
	return c.commandFromFile(name)
}

// AgentCLI 是 agent CLI 的起法：bin 为空 = 未配置；prompt 由调用方追加在 args 之后。
func (c *Config) AgentCLI() (bin string, args []string) {
	return c.Cmd("claude"), c.StringList("claudeArgs", []string{"-p"}, "HARNESS_CLAUDE_ARGS")
}

var remoteNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// GitRemote 是钩子用的远端名：配置 gitRemote / HARNESS_GIT_REMOTE，不合法或没配 = "origin"。
func (c *Config) GitRemote() string {
	v := c.String("gitRemote", "", "HARNESS_GIT_REMOTE")
	if remoteNameRe.MatchString(v) {
		return v
	}
	return "origin"
}

// GitRemoteOrEmpty 是工具用的远端名：空 = 不 fetch、不读远端 ref。
func (c *Config) GitRemoteOrEmpty() string {
	v := c.String("gitRemote", "", "HARNESS_GIT_REMOTE")
	if remoteNameRe.MatchString(v) {
		return v
	}
	return ""
}

// MainBranchNames 是主干分支名（不读仓）：配置 defaultBranch → 兜底 [main master]。
func (c *Config) MainBranchNames() []string {
	if v := c.String("defaultBranch", "", "HARNESS_DEFAULT_BRANCH"); v != "" {
		return []string{v}
	}
	return []string{"main", "master"}
}

// DefaultBranches 是主干分支名候选：配置 defaultBranch → `<remote>/HEAD` 指向的分支（repo 非空且配了 git）
// → 兜底 [main master]。
func (c *Config) DefaultBranches(ctx context.Context, repo string) []string {
	if v := c.String("defaultBranch", "", "HARNESS_DEFAULT_BRANCH"); v != "" {
		return []string{v}
	}
	git := c.Cmd("git")
	if repo == "" || git == "" {
		return []string{"main", "master"}
	}
	r := c.GitRemote()
	res, err := c.Runner().Run(ctx, sysexec.Cmd{
		Path: git, Args: []string{"-C", repo, "symbolic-ref", "--short", "refs/remotes/" + r + "/HEAD"},
		Timeout: 3 * time.Second,
	})
	out := strings.TrimSpace(string(res.Stdout))
	if err == nil && strings.HasPrefix(out, r+"/") {
		return []string{out[len(r)+1:]}
	}
	return []string{"main", "master"}
}

// MainRefShowRe 匹配「按主干 ref 读文件」的命令：`git [-C <dir>] show <remote>/<主干>:`。
func (c *Config) MainRefShowRe() *regexp.Regexp {
	names := c.MainBranchNames()
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return regexp.MustCompile(`git\s+(?:-C\s+\S+\s+)?show\s+` + regexp.QuoteMeta(c.GitRemote()) +
		`/(?:` + strings.Join(q, "|") + `):`)
}

// TokenEnvRe 是 gitlab.tokenEnv 允许的形态：大写环境变量名、以 TOKEN 结尾。
// 防止配置把任意环境变量（如 AWS_SECRET_ACCESS_KEY）当 token 发出去。
var TokenEnvRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*TOKEN$`)

// GitLab 是 GitLab 访问参数。
type GitLab struct {
	URL      string // 去掉尾部 `/`；不是 https → 空（视为未配置）
	Host     string // URL 的 host（含端口）；未配置 = 空
	Token    string // 只来自环境变量；空 = 没有
	TokenEnv string // 实际读 token 的环境变量名；空 = 配置的 tokenEnv 形态不合法 / 没有 gitlab 段
	API      string // URL + "/api/v4"；未配置 = 空
}

// GitLab 取访问参数。🔴 URL 与 token 只认同一来源：配置文件的 `gitlab` 段（`url` + `tokenEnv`）。
//   - URL 只来自配置文件的 gitlab.url，**不读任何环境变量**：项目级 settings 的 `env` 能注入环境变量，
//     读了就等于让项目改写 token 发往的主机。只接受 https。
//   - 配置文件位于当前项目（cwd 向上找到的第一个含 `.git` 的目录）之内 → 整个 gitlab 段忽略：
//     项目仓自带的配置文件同样不能改写 token 发往的主机。
//   - token 只来自 tokenEnv 指的环境变量（必须形如 `^[A-Z][A-Z0-9_]*TOKEN$`）；没写 tokenEnv 时默认 GITLAB_TOKEN；
//     写了就只认它，**不回退** GITLAB_TOKEN（那可能是另一个 GitLab 的 token）；形态不合法 → 视为没有 token。
//   - token 不进配置文件。
func (c *Config) GitLab() GitLab {
	out := GitLab{TokenEnv: "GITLAB_TOKEN"}
	g, _ := c.data["gitlab"].(map[string]any)
	if g == nil || c.fileInProject() {
		return GitLab{}
	}
	raw, _ := g["url"].(string)
	raw = strings.TrimRight(raw, "/")
	if u, err := url.Parse(raw); err == nil && raw != "" && u.Scheme == "https" && u.Host != "" {
		out.URL, out.Host, out.API = raw, u.Host, raw+"/api/v4"
	}
	if te, has := g["tokenEnv"]; has {
		s, _ := te.(string)
		if !TokenEnvRe.MatchString(s) {
			out.TokenEnv = ""
			return out
		}
		out.TokenEnv = s
	}
	out.Token = c.Env(out.TokenEnv)
	return out
}

// fileInProject 判实际读到的配置文件是不是在当前项目目录之内。
func (c *Config) fileInProject() bool {
	if c.file == "" {
		return false
	}
	root := projectRoot(c.cwd())
	if root == "" {
		return false
	}
	return within(realPath(c.file), realPath(root))
}

func (c *Config) cwd() string {
	if c.opts.Cwd != "" {
		return c.opts.Cwd
	}
	d, _ := os.Getwd()
	return d
}

// projectRoot 是 dir 向上找到的第一个含 `.git`（目录或文件）的目录；找不到 → 空（不在任何项目里）。
// 不拿 cwd 本身兜底：cwd 是 $HOME 时会把 ~/.claude/ 下的用户级配置误判成「项目内」。
func projectRoot(dir string) string {
	if dir == "" {
		return ""
	}
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func within(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
