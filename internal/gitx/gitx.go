// Package gitx 是经配置调用 git 的薄封装：可执行文件来自 config.Cmd("git")，
// 执行走 config.Runner()（测试可拦截网络子命令）。没配 git → ErrNoGit，调用方放行。
package gitx

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// ErrNoGit 表示没配 commands.git / HARNESS_CMD_GIT（能力关闭）。
var ErrNoGit = errors.New("gitx: 未配置 git")

// Timeout 是单条 git 命令的默认超时。
const Timeout = 10 * time.Second

// Run 在 dir 里跑 `git -C <dir> <args...>`，返回去掉首尾空白的 stdout。非零退出 → error。
func Run(ctx context.Context, c *config.Config, dir string, args ...string) (string, error) {
	git, ok := c.Need("git")
	if !ok {
		return "", ErrNoGit
	}
	full := append([]string{"-C", dir}, args...)
	res, err := c.Runner().Run(ctx, sysexec.Cmd{Path: git, Args: full, Timeout: Timeout})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}
