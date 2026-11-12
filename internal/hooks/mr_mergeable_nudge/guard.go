// Package mr_mergeable_nudge：「提了 MR」≠「合得进去」。
//
// 事件：PostToolUse:Bash 记下本会话推过哪些分支；Stop 时回读这些分支上的 MR，
// 有冲突 / head_pipeline 红 / 还在跑 / 还在 Draft 就报出来（rules/always-on.md §2b「跑了 ≠ 生效」）。
//
// 判据不是「有没有提 MR」，是「提完有没有回读它的 has_conflicts 和 head_pipeline」。
// 两者都不是提交那一刻就知道的：冲突取决于此刻的主线，流水线要跑几分钟，所以触发点选 Stop。
//
// 只报本会话推过的分支，不扫全部 open MR。同一批结果只报一次。
// fail-open：未启用、没配 stateDir、没配 gitlab.url / GITLAB_TOKEN、origin 主机不是 gitlab.url 主机、
// 任何异常，一律放行。GitLab 访问统一走 internal/gitlab（请求只发往 gitlab.url）。
package mr_mergeable_nudge

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/pushparse"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "mr-mergeable-nudge"

const (
	budget      = 7 * time.Second // 整体预算，超了就放弃（宁可不报，也不卡住 Stop）
	minLeft     = 300 * time.Millisecond
	maxBranches = 6
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		UsesGitLab:          true,
		HonorStopHookActive: true, // Stop 拦过一次后 stop_hook_active=true 时放行，防循环
		Probe:               &registry.NetProbe{Payloads: []string{"post-bash-push-main", "stop"}},
		Run:                 run,
	})
}

var (
	// 只认**执行位**的 git push，锚点同 incident-ref-guard（命令里提到不算）。
	pushRe     = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?push\b`)
	segSplitRe = regexp.MustCompile(`[\n;]|&&|\|\||\|`)
	cdRe       = regexp.MustCompile(`^\s*\(*\s*cd\s+(\S+)\s*$`)
	segPushRe  = regexp.MustCompile(`(?:^|\s)git\s+(?:-C\s+\S+\s+)?push\b`)
	dashCRe    = regexp.MustCompile(`git\s+-C\s+(\S+)`)
	quoteEnds  = regexp.MustCompile(`^['"]|['"]$`)
)

// BranchOf 从命令里取「推的是哪条分支」；只写 remote / 只写 HEAD → ""（判不出，不猜）。
func BranchOf(cmd string) string {
	if !pushRe.MatchString(cmd) {
		return ""
	}
	for _, seg := range pushparse.Segments(cmd) {
		if !pushparse.IsPushSeg(seg) {
			continue
		}
		r := pushparse.ParseSeg(seg)
		if r.Deletes || r.Tags || len(r.Branches) == 0 || r.Branches[0] == "HEAD" {
			return ""
		}
		return r.Branches[0]
	}
	return ""
}

// PushDirOf 是 push 实际所在目录：`git -C` 优先，其次是 push 之前最后一个 `cd`，最后才是 hook 的 cwd。
// 只认 `-C` 时，`cd <别的仓> && git push` 会被记到会话工作目录那个仓的同名分支上。
func PushDirOf(home, cmd, cwd string) string {
	dir := cwd
	if dir == "" {
		dir = "."
	}
	prev := dir
	for _, seg := range segSplitRe.Split(cmd, -1) {
		// `(cd x && …)` 子 shell 也认；`cd -` 回到上一个目录，不当成名叫 `-` 的目录
		if m := cdRe.FindStringSubmatch(seg); m != nil {
			next := prev
			if m[1] != "-" {
				next = abs(home, dir, m[1])
			}
			prev, dir = dir, next
			continue
		}
		if segPushRe.MatchString(seg) {
			if m := dashCRe.FindStringSubmatch(seg); m != nil {
				return abs(home, dir, m[1])
			}
			return dir
		}
	}
	return dir
}

// abs 解析路径：相对路径接在 base 后（`~` 展开到 home）。
func abs(home, base, d string) string {
	t := quoteEnds.ReplaceAllString(d, "")
	switch {
	case t == "~":
		return home
	case strings.HasPrefix(t, "~/"):
		return filepath.Join(home, t[2:])
	case filepath.IsAbs(t):
		return filepath.Clean(t)
	}
	p, err := filepath.Abs(filepath.Join(base, t))
	if err != nil {
		return filepath.Join(base, t)
	}
	return p
}

// MR 是 MR 详情里用到的字段。
type MR struct {
	IID          int    `json:"iid"`
	HasConflicts bool   `json:"has_conflicts"`
	Draft        bool   `json:"draft"`
	WebURL       string `json:"web_url"`
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

// PipelineStatusOf：MR 的流水线状态只认 `head_pipeline`，不取「这个分支上最新一条」：一个 sha 上可以同时挂
// push / merge_request_event / api 三条流水线，状态互相独立；MR 页面看的是 head_pipeline。
func PipelineStatusOf(mr MR) string {
	if mr.HeadPipeline == nil || mr.HeadPipeline.Status == "" {
		return "无"
	}
	return mr.HeadPipeline.Status
}

// Problems 是一个 MR 现在合不进去的原因（空 = 没问题）。
func Problems(d MR) []string {
	pst := PipelineStatusOf(d)
	var why []string
	if d.HasConflicts {
		why = append(why, "🔴 有冲突")
	}
	if pst == "failed" {
		why = append(why, "🔴 流水线红")
	}
	if pst == "running" || pst == "pending" || pst == "created" {
		why = append(why, "⏳ 流水线还在跑（"+pst+"）")
	}
	if d.Draft {
		why = append(why, "Draft")
	}
	return why
}

type pushRec struct {
	Key    string `json:"key"`
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
}

type state struct {
	Pushes  []pushRec `json:"pushes"`
	LastSig string    `json:"lastSig,omitempty"`
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir("mr-mergeable")
	if !ok {
		return hookio.Pass()
	}
	sf := hookio.SessionFile(dir, p.SessionID)
	var warns []string
	cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: func(m string) { warns = append(warns, m) }})
	if !cl.Configured() {
		return hookio.Pass() // 没接入 GitLab：不记账、不吵
	}
	switch p.HookEventName {
	case "PostToolUse":
		record(ctx, c, cl, p, sf)
		if len(warns) > 0 {
			return hookio.Note(strings.Join(warns, "\n") + "\n")
		}
	case "Stop":
		return judge(ctx, cl, sf)
	}
	return hookio.Pass()
}

// ① 记账
func record(ctx context.Context, c *config.Config, cl *gitlab.Client, p *hookio.Payload, sf string) {
	if p.ToolName != "Bash" {
		return
	}
	cmd := p.Command()
	br := BranchOf(cmd)
	if br == "" {
		return
	}
	remote, err := gitx.Run(ctx, c, PushDirOf(c.Home(), cmd, p.Cwd), "remote", "get-url", c.GitRemote())
	if err != nil {
		return
	}
	repo, ok := cl.ForRemote(remote) // origin 主机不是 gitlab.url 主机 → 不记账、不发请求
	if !ok {
		return
	}
	var st state
	hookio.LoadJSON(sf, &st)
	key := repo + "#" + br
	seen := false
	for _, x := range st.Pushes {
		seen = seen || x.Key == key
	}
	if !seen {
		st.Pushes = append(st.Pushes, pushRec{Key: key, Repo: repo, Branch: br})
	}
	if len(st.Pushes) > maxBranches {
		st.Pushes = st.Pushes[len(st.Pushes)-maxBranches:]
	}
	_ = hookio.SaveJSON(sf, st)
}

var errBudget = errors.New("budget")

func api(ctx context.Context, cl *gitlab.Client, p string, v any) error {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= minLeft {
		return errBudget
	}
	r := cl.GetJSON(ctx, p)
	if !r.OK {
		return errors.New(r.Err)
	}
	return json.Unmarshal(r.Data, v)
}

// ② Stop 时回读
func judge(ctx context.Context, cl *gitlab.Client, sf string) hookio.Result {
	var st state
	hookio.LoadJSON(sf, &st)
	if len(st.Pushes) == 0 {
		return hookio.Pass()
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var bad []string
	for _, p := range st.Pushes {
		if line, ok := check(ctx, cl, p); ok {
			bad = append(bad, line)
		}
	}
	// 报过就不再报同一批，避免每次 Stop 都吵
	sig := strings.Join(bad, "|")
	if len(bad) == 0 || st.LastSig == sig {
		return hookio.Pass()
	}
	st.LastSig = sig
	_ = hookio.SaveJSON(sf, st)
	return hookio.Block(message(bad))
}

// check 回读一个分支的 MR；预算用尽或网络问题 → 不报（fail-open）。
func check(ctx context.Context, cl *gitlab.Client, p pushRec) (string, bool) {
	enc := url.PathEscape(p.Repo)
	var list []MR
	if api(ctx, cl, "/projects/"+enc+"/merge_requests?state=opened&source_branch="+url.QueryEscape(p.Branch), &list) != nil || len(list) == 0 {
		return "", false
	}
	var d MR
	if api(ctx, cl, "/projects/"+enc+"/merge_requests/"+strconv.Itoa(list[0].IID), &d) != nil {
		return "", false
	}
	why := Problems(d)
	if len(why) == 0 {
		return "", false
	}
	return "  ▸ " + p.Repo + " !" + strconv.Itoa(d.IID) + "  " + strings.Join(why, " · ") + "\n      " + d.WebURL, true
}

func message(bad []string) string {
	return "🔴 本会话推上去的分支里，有 MR **现在合不进去**——别在回复里写「可以合」：\n\n" +
		strings.Join(bad, "\n") + "\n\n" +
		"判据（rules/always-on.md §2b「跑了 ≠ 生效」）：\n" +
		"  ❌ 不算数：MR 创建成功、push 成功、本地 CI 全绿\n" +
		"  ✅ 要看的：has_conflicts=false 且 **MR 的 head_pipeline** = success\n" +
		"     （不是「分支上最新一条」——同一个 sha 上 push / merge_request_event / api 三条流水线状态互相独立）\n\n" +
		"流水线还在跑的，等它跑完再下结论；红的先看 job 日志再说能不能合。\n"
}
