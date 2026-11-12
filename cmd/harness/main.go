// Command harness 是本仓唯一的二进制：钩子、CI 门、工具、装机、清单。
//
//	harness hook <name>          读 stdin 的 Claude Code 钩子载荷，按协议输出（默认关闭：未启用零输出 exit 0）
//	harness check <name> [args]  CI 门：0 干净 / 1 命中 / 2 工具自身坏了
//	harness tool <name> [args]   工具（--describe 打印参数与返回契约）
//	harness install [--apply|--check] [--home <仓根>] [--bin <二进制>]
//	                             装机（默认预演不写；坏 settings.json 中止不改；写前备份）
//	harness list                 列出全部钩子 / 门 / 工具与注册的 事件:matcher
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"

	_ "github.com/wjyfelen/ai-dev-harness/internal/checks/all"
	_ "github.com/wjyfelen/ai-dev-harness/internal/hooks/all"
	_ "github.com/wjyfelen/ai-dev-harness/internal/tools/all"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, config.Default()))
}

const usage = `用法：
  harness hook <name>            钩子（stdin = 载荷）
  harness check <name> [args]    CI 门
  harness tool <name> [args]     工具（--describe 看契约）
  harness install [--apply|--check] [--home <仓根>] [--bin <harness 二进制>]
  harness list                   列出全部注册项
`

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, c *config.Config) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	env := &registry.Env{Ctx: ctx, Config: c, Stdin: stdin, Stdout: stdout, Stderr: stderr}
	switch args[0] {
	case "hook":
		return runHook(ctx, args[1:], stdin, stdout, stderr, c)
	case "check":
		return runCheck(env, args[1:])
	case "tool":
		return runTool(env, args[1:])
	case "install":
		return runInstall(env, args[1:])
	case "list":
		return runList(stdout)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "未知子命令 %q\n%s", args[0], usage)
	return 2
}

// runHook 是钩子入口。🔴 任何异常 / 未知钩子名都零输出 exit 0：门自己坏了不能挡住正常工作。
func runHook(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, c *config.Config) int {
	if len(args) != 1 {
		return 0
	}
	h, ok := registry.LookupHook(args[0])
	if !ok {
		return 0
	}
	o := hookrun.Dispatch(ctx, h, stdin, c)
	_, _ = stdout.Write(o.Stdout)
	_, _ = stderr.Write(o.Stderr)
	return o.Exit
}

func runCheck(e *registry.Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(e.Stderr, "用法：harness check <name> [args]（harness list 看全部门）")
		return 2
	}
	ch, ok := registry.LookupCheck(args[0])
	if !ok {
		fmt.Fprintf(e.Stderr, "🔴 没有叫 %q 的门\n", args[0])
		return 2
	}
	e.Args = args[1:]
	return ch.Run(e)
}

func runTool(e *registry.Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(e.Stderr, "用法：harness tool <name> [args]（harness list 看全部工具）")
		return 2
	}
	t, ok := registry.LookupTool(args[0])
	if !ok {
		fmt.Fprintf(e.Stderr, "🔴 没有叫 %q 的工具\n", args[0])
		return 2
	}
	if len(args) == 2 && args[1] == "--describe" {
		return printJSON(e.Stdout, t.Describe)
	}
	e.Args = args[1:]
	return t.Run(e)
}
