// Package review_accuracy_weekly：Review 准确率周编排
// （判据：docs/process/review-accuracy.md）。
//
// 8 步：提取 → 打标签 → git 比对 → 统计 → 起草 → 复核 → MR → 轮询流水线 → 通知。
// 退出码：0 正常 / 1 = 本周结局 failed 或运行异常 / 2 = 参数错（缺 HARNESS_REVIEW_ACCURACY_PROJECT）。
// 🔴 不信退出码信产物：agent CLI 退出 0 但没写 labels / 没开 MR，一律按产物判。
// 🔴 不合并任何 MR。
// 🔴 数据外发：本工具会把**本机 agent 会话记录的提取物**（extract.jsonl：会话里 review 类 Agent 调用的
// 描述、报告与上下文窗口）交给配置的 agent CLI（commands.claude）处理——会话里出现过的代码、日志、
// 内部信息会随之发给该 CLI 背后的模型服务。`--dry-run` / `--calibrate` 同样会跑打标签腿（只是不开 MR、不通知）。
// agent 子进程的环境变量走白名单（见 AgentEnv）；开 MR / 改 MR 描述由编排器自己经 internal/gitlab 做。
//
// 配置（与钩子同一套；凭证只走环境变量）：gitlab.url + gitlab.tokenEnv（默认 GITLAB_TOKEN）、keepEnv、
// git、gitRemote（空 = 不 fetch、读本地分支）、defaultBranch、commands.claude + claudeArgs、
// HARNESS_NOTIFY_CMD / HARNESS_CMD_NOTIFY / commands.notify（sh -c，正文从 stdin 读；没配 = 打到 stderr）、
// stateDir（写到 <根>/review-accuracy/<周>）、sessionLogDir、HARNESS_REVIEW_ACCURACY_PROJECT、HARNESS_HOME、
// HARNESS_REVIEW_MEMORY_FILES（评审记忆文件，规范仓内相对路径，逗号分隔）。
// 必需项（stateDir、git、agent CLI）任一没配 → 打印「未配置，跳过」exit 0。
package review_accuracy_weekly

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/tools/review_code_diff"
	"github.com/wjyfelen/ai-dev-harness/internal/tools/review_extract"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "review-accuracy-weekly"

// DataEgress 是数据外发声明（--describe 与 docs/dev/tools.md 同口径）。
const DataEgress = "会把本机 agent 会话记录的提取物（extract.jsonl）交给配置的 agent CLI（commands.claude）及其背后的模型服务；--dry-run / --calibrate 也会发送。agent 子进程不继承 token 类环境变量。"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "review 准确率周编排：提取→打标签→比对→统计→起草→复核→MR→流水线→通知；从不合并", Status: registry.Implemented,
		Describe: map[string]any{
			"tool": Name, "purpose": "Review 准确率周编排：提取→打标签→git 比对→统计→起草→复核→MR→流水线→通知",
			"usage":      "harness tool review-accuracy-weekly [--days 7] [--dry-run] [--calibrate]（配置见包注释）",
			"dataEgress": DataEgress,
			"response":   map[string]any{"format": "stdout 一行 JSON：{outcome, week, dir, mr?, pipeline?, reasons}；failed 时 exit 1"},
		},
		Run: run,
	})
}

// baseKeepEnv 是 agent 子进程默认保留的基础环境变量（白名单）；其余一律不传。
var baseKeepEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "TMPDIR", "TZ"}

// AgentEnv 是 agent CLI 子进程的环境：**白名单**——只保留 baseKeepEnv 与配置 keepEnv（或 HARNESS_AGENT_KEEP_ENV，
// 逗号分隔）里列出的变量名。agent CLI 自己登录要用的变量（如它的 OAuth token）由使用者显式列进 keepEnv。
// 🔴 GitLab token（GITLAB_TOKEN 与 gitlab.tokenEnv 指的那个）即便列进 keepEnv 也不传：agent 不需要、也不该拿到代码托管凭证。
// 返回值恒非 nil（nil 会让子进程继承整个父进程环境）。
func AgentEnv(c *config.Config, environ []string) []string {
	keep := map[string]bool{}
	for _, k := range baseKeepEnv {
		keep[k] = true
	}
	for _, k := range c.StringList("keepEnv", nil, "HARNESS_AGENT_KEEP_ENV") {
		keep[k] = true
	}
	delete(keep, "GITLAB_TOKEN")
	if te := c.GitLab().TokenEnv; te != "" {
		delete(keep, te)
	}
	out := []string{}
	for _, kv := range environ {
		k, _, found := strings.Cut(kv, "=")
		if found && keep[k] {
			out = append(out, kv)
		}
	}
	return out
}

// runAgent 起一次 agent CLI：bin + args + prompt，环境经 AgentEnv 剥过。
func runAgent(ctx context.Context, c *config.Config, prompt string, timeout time.Duration) AgentResult {
	bin, args := c.AgentCLI()
	res, err := c.Runner().Run(ctx, sysexec.Cmd{Path: bin, Args: append(append([]string{}, args...), prompt), Env: AgentEnv(c, c.Environ()), Timeout: timeout})
	code := res.ExitCode
	var ee *sysexec.ExitError
	if err != nil && !errors.As(err, &ee) {
		code = -1
	}
	return AgentResult{Status: code, Stdout: string(res.Stdout)}
}

// gitlabCall 是编排器自己的 GitLab 出口：一律走 internal/gitlab（只许 https、主机严格一致、不跟跳转、
// token 只进请求头）；只有编排器调 API，agent 子进程拿不到 token。
func gitlabCall(ctx context.Context, c *config.Config, stderr io.Writer) func(string, string, any) (any, error) {
	cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: func(s string) { fmt.Fprintln(stderr, s) }})
	return func(method, p string, body any) (any, error) {
		if !cl.Configured() {
			return nil, errors.New("未配置 gitlab.url / GITLAB_TOKEN")
		}
		r := cl.Request(ctx, method, "/"+p, body)
		if r.Data == nil {
			if r.Err != "" {
				return nil, errors.New(reviewacc.Redact(r.Err))
			}
			return nil, nil
		}
		var v any
		if err := json.Unmarshal(r.Data, &v); err != nil {
			return nil, err
		}
		return v, nil
	}
}

// RealDeps 是生产依赖。
func RealDeps(ctx context.Context, c *config.Config, o Opts, stderr io.Writer) Deps {
	diff := review_code_diff.Tool{Ctx: ctx, C: c}
	return Deps{
		// 提取在进程内调 review-extract（同一份配置：sessionLogDir 没配 → 不写文件 → 本周按「提取失败」）
		Extract: func(out string, days int) error {
			_, err := review_extract.Extract(c, c.SessionLogDir(), float64(days), out, io.Discard, stderr)
			return err
		},
		ReadRepoFile: func(spec string) (string, bool) {
			s, err := toolutil.Git(ctx, c, o.RepoDir, 60*time.Second, "show", spec)
			return s, err == nil
		},
		Diff: DiffDeps{
			Resolve: func(repo, ts string, shas []string, branch string) (string, string, string) {
				r := diff.Resolve(review_code_diff.ResolveOpts{Repo: repo, Ts: ts, Shas: shas, Branch: branch})
				return r.Status, r.ReviewSha, r.FinalSha
			},
			DiffAt: func(repo, file string, line float64, section, from, to string) string {
				return diff.DiffAt(review_code_diff.DiffOpts{Repo: repo, File: file, Line: line, Section: section, From: from, To: to}).Status
			},
		},
		GitLab: gitlabCall(ctx, c, stderr),
		// 通知命令来自配置（HARNESS_NOTIFY_CMD / commands.notify）：正文走 stdin；没配就打到 stderr——本地周产物目录里的报告始终在。
		Notify: func(text string) {
			cmd := c.ShellCmd("notify", "HARNESS_NOTIFY_CMD")
			if cmd == "" {
				fmt.Fprintln(stderr, reviewacc.Redact(text))
				return
			}
			toolutil.Shell(ctx, c, cmd, []byte(reviewacc.Redact(text)), 30*time.Second)
		},
		Now: c.Now,
		Sleep: func(d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		},
		// @agent-role: draft —— 打标签 / 起草腿；复核腿是独立调用点，见下方 ReviewClaude
		Claude: func(prompt string, timeout time.Duration) AgentResult { return runAgent(ctx, c, prompt, timeout) },
		// @agent-role: review —— 复核起草腿的 MR，只删不成立的条目
		ReviewClaude: func(prompt string, timeout time.Duration) AgentResult { return runAgent(ctx, c, prompt, timeout) },
	}
}

// ReportMainError 是运行异常的兜底：dry-run / calibrate 下不对外发通知（设计意图就是「只写本地，不对外」）。
func ReportMainError(err error, o Opts, notify func(string)) string {
	msg := toolutil.Clip(err.Error(), 200)
	if !o.DryRun && !o.Calibrate {
		notify(msg)
	}
	return msg
}

func parseDays(args []string) int {
	if !toolutil.Has(args, "--days") {
		return 7
	}
	// 🔴 `--days` 给了但没跟值（或跟了非法值）兜成默认值 7，别让怪值传进时间窗
	n, err := strconv.Atoi(toolutil.Val(args, "--days", ""))
	if err != nil || n <= 0 {
		return 7
	}
	return n
}

func missing(c *config.Config) []string {
	var out []string
	bin, _ := c.AgentCLI()
	for _, x := range [][2]string{{"stateDir", c.StateBase()}, {"git", c.Cmd("git")}, {"claude", bin}} {
		if x[1] == "" {
			out = append(out, x[0])
		}
	}
	return out
}

func run(e *registry.Env) int {
	c := e.Config
	if m := missing(c); len(m) > 0 {
		toolutil.Skip(e.Stderr, strings.Join(m, " / "))
		return 0
	}
	repo := toolutil.RepoRoot(c)
	o := Opts{StateRoot: filepath.Join(c.StateBase(), "review-accuracy"), Days: parseDays(e.Args),
		Remote: c.GitRemoteOrEmpty(), BaseBranch: toolutil.DefaultBranch(e.Ctx, c, repo),
		DryRun: toolutil.Has(e.Args, "--dry-run"), Calibrate: toolutil.Has(e.Args, "--calibrate"),
		RepoDir: repo, Project: c.Env("HARNESS_REVIEW_ACCURACY_PROJECT")}
	for _, x := range strings.Split(c.Env("HARNESS_REVIEW_MEMORY_FILES"), ",") {
		if x = strings.TrimSpace(x); x != "" {
			o.MemoryFiles = append(o.MemoryFiles, x)
		}
	}
	if o.Project == "" && !o.DryRun && !o.Calibrate {
		fmt.Fprintln(e.Stderr, "缺 HARNESS_REVIEW_ACCURACY_PROJECT（规范仓在 GitLab 上的路径）。只想看统计可加 --dry-run / --calibrate")
		return 2
	}
	if o.Remote != "" { // 取不到就用本地 ref，结果里会少开放 MR 信息
		_, _ = toolutil.Git(e.Ctx, c, o.RepoDir, 60*time.Second, "fetch", "--quiet", o.Remote)
	}
	d := RealDeps(e.Ctx, c, o, e.Stderr)
	r, err := RunWeek(d, o)
	if err != nil {
		// 🔴 必须兜住运行异常，不能静默——否则定时任务跑挂了，除了 cron 日志没人知道。
		msg := ReportMainError(err, o, func(m string) {
			d.Notify(fmt.Sprintf("🔴 review 准确率 %s：运行异常 %s", reviewacc.IsoWeek(d.Now()), m))
		})
		fmt.Fprintln(e.Stderr, msg)
		return 1
	}
	fmt.Fprintln(e.Stdout, string(toolutil.Marshal(r, 0)))
	if r.Outcome == "failed" {
		return 1
	}
	return 0
}
