package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/wjyfelen/ai-dev-harness/internal/install"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func printJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 2
	}
	return 0
}

func runList(w io.Writer) int {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "类型\t名字\t状态\t档位\t事件:matcher")
	for _, h := range registry.Hooks() {
		extra := ""
		if h.UsesGitLab {
			extra = "  [GitLab]"
		}
		fmt.Fprintf(tw, "hook\t%s\t%s\t%s\t%s%s\n", h.Name, h.Status, h.Kind, strings.Join(h.Events, " "), extra)
	}
	for _, c := range registry.Checks() {
		fmt.Fprintf(tw, "check\t%s\t%s\t-\t%s\n", c.Name, c.Status, c.Summary)
	}
	for _, t := range registry.Tools() {
		fmt.Fprintf(tw, "tool\t%s\t%s\t-\t%s\n", t.Name, t.Status, t.Summary)
	}
	if err := tw.Flush(); err != nil {
		return 2
	}
	return 0
}

type installArgs struct {
	mode      install.Mode
	home, bin string
}

func parseInstallArgs(args []string) (installArgs, error) {
	a := installArgs{mode: install.Dry}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--apply":
			a.mode = install.Apply
		case "--dry-run":
			a.mode = install.Dry
		case "--check":
			a.mode = install.Check
		case "--home", "--bin":
			if i+1 >= len(args) {
				return a, fmt.Errorf("%s 缺值", args[i])
			}
			if args[i] == "--home" {
				a.home = args[i+1]
			} else {
				a.bin = args[i+1]
			}
			i++
		default:
			return a, fmt.Errorf("未知参数 %s（支持 --apply / --dry-run / --check / --home <仓根> / --bin <二进制>）", args[i])
		}
	}
	return a, nil
}

// findHome：--home > $HARNESS_HOME > 从当前目录往上找本仓根。
// 🔴 显式给的路径同样要过仓根特征校验（含 go.mod 与 rules/always-on.md）：指错（如 --home ~/.claude）就拒绝，
// 不拿它去写 settings.json。
func findHome(flag, env string) (string, error) {
	for _, c := range []string{flag, env} {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			return "", err
		}
		if !isRepoRoot(abs) {
			return "", fmt.Errorf("%s 不是本仓根（缺 go.mod 或 rules/always-on.md）", abs)
		}
		return abs, nil
	}
	d, err := os.Getwd()
	for err == nil {
		if isRepoRoot(d) {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return "", fmt.Errorf("找不到本仓根：用 --home 指定，或在仓内运行")
}

func isRepoRoot(d string) bool {
	return fileExists(filepath.Join(d, "go.mod")) && fileExists(filepath.Join(d, "rules", "always-on.md"))
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// findBin：--bin > 当前可执行文件（解析软链）。`go run` 的临时二进制不能写进 settings.json。
func findBin(flag string) (string, error) {
	p := flag
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		p = exe
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	return abs, nil
}

func isTempBuild(bin string) bool {
	return strings.Contains(bin, string(filepath.Separator)+"go-build")
}

func runInstall(e *registry.Env, args []string) int {
	a, err := parseInstallArgs(args)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	home, err := findHome(a.home, e.Config.HarnessHome())
	if err != nil {
		fmt.Fprintln(e.Stderr, "🔴 "+err.Error())
		return 2
	}
	bin, err := findBin(a.bin)
	if err != nil {
		fmt.Fprintln(e.Stderr, "🔴 定位 harness 二进制失败："+err.Error())
		return 2
	}
	if isTempBuild(bin) && a.mode == install.Apply {
		fmt.Fprintln(e.Stderr, "🔴 当前是 `go run` 的临时二进制，写进 settings.json 下次就找不到了。先 `go build -o <固定路径>/harness ./cmd/harness`，再用 --bin 指定或直接运行它")
		return 2
	}
	cdir := e.Config.Env("CLAUDE_CONFIG_DIR")
	if cdir == "" {
		cdir = filepath.Join(e.Config.Home(), ".claude")
	}
	wants, skipped := install.FromRegistry(registry.Hooks())
	fmt.Fprintf(e.Stdout, "本仓：%s\nClaude 配置目录：%s\nharness 二进制：%s\n", home, cdir, bin)
	if a.mode == install.Dry {
		fmt.Fprintln(e.Stdout, "（预演模式：不写任何文件；确认无误后加 --apply 执行）")
	}
	miss := install.Run(install.Options{Home: home, ClaudeDir: cdir, Bin: bin, Mode: a.mode, Wants: wants, Skipped: skipped, Out: e.Stdout})
	return installExit(e.Stdout, a.mode, miss)
}

func installExit(w io.Writer, mode install.Mode, miss int) int {
	fmt.Fprintln(w)
	switch {
	case miss == install.Aborted:
		fmt.Fprintln(w, "🔴 已中止，未写任何文件。")
		return install.Aborted
	case mode == install.Dry:
		fmt.Fprintln(w, "⏭ 预演结束，未写任何文件。加 --apply 执行。")
		return 0
	case miss == 0:
		fmt.Fprintln(w, "✅ 全部就位。新开一个 Claude Code 会话生效（已开的会话不会重读 settings.json）。")
		return 0
	}
	fmt.Fprintf(w, "🔴 %d 处缺项 —— 见上面的 🔴 行。\n", miss)
	return 1
}
