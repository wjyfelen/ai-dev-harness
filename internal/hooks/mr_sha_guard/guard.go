// Package mr_sha_guard：MR 提出之后再推的 commit，合并时取的是点合那一刻的 HEAD。
//
// 事件：PostToolUse:Bash（提醒档：exit 2 + stderr，命令本身已执行完）。
//
// 判定（全机械，两条）：
//
//	A. push 的目标分支上有 **open** 的 MR
//	   → 提醒「该 MR 的 sha 已变，必须告诉用户；合并前确认取的是最新」
//	B. 该分支上的 MR **已经合并/关闭**，而刚推的 commit 还不在主干里
//	   → 这些 commit 搁浅了：MR 合并的那一刻这条分支就作废了
//	只判 A 等于只回答「推上去了没有」；B 回答的是「进主干了没有」。
//
// 远端名取 push 命令里写的那个，没写用配置 gitRemote（默认 origin）；主干名取配置 defaultBranch → <remote>/HEAD。
// 一律 fail-open：未启用、没配 git、没配 gitlab.url / GITLAB_TOKEN、远端主机不是 gitlab.url 主机、
// 没网、超时、解析失败，全部静默放过。GitLab 访问统一走 internal/gitlab（请求只发往 gitlab.url）。
package mr_sha_guard

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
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
const Name = "mr-sha-guard"

const apiTimeout = 4 * time.Second // API 超时；宁可放过也不拖慢

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash"}, Kind: registry.Nudge, Status: registry.Implemented,
		UsesGitLab: true,
		Probe: &registry.NetProbe{Payloads: []string{"post-bash-push-bare"},
			Expect: []string{"source_branch=feat%2Fx"}, Forbid: []string{"source_branch=null"}},
		Run: run,
	})
}

var (
	// 锚定命令边界，避免 "echo git push" 这类误触
	pushCmdRe = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?push\b`)
	dashCRe   = regexp.MustCompile(`git\s+-C\s+(\S+)`)
	remoteRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// Verdict 是纯判定：给定「有没有 open MR」「有没有已合/已关的 MR」「领先主干几个 commit」，
// 返回 "open" | "stranded" | ""。
func Verdict(hasOpen, hasDone bool, ahead int) string {
	if hasOpen {
		return "open"
	}
	if hasDone && ahead > 0 {
		return "stranded"
	}
	return ""
}

// 目标分支解析结果的种类。
const (
	TargetBranch  = iota // 推的是一个具体分支
	TargetCurrent        // 没写 refspec / 只写 HEAD → 当前分支
	TargetSkip           // 删分支 / 推 tag
)

// TargetBranchOf 是第一个 push 段推的目标分支。
func TargetBranchOf(cmd string) (string, int) {
	seg, ok := firstPushSeg(cmd)
	if !ok {
		return "", TargetCurrent
	}
	r := pushparse.ParseSeg(seg)
	if r.Deletes || r.Tags {
		return "", TargetSkip
	}
	if len(r.Branches) == 0 || r.Branches[0] == "HEAD" {
		return "", TargetCurrent
	}
	return r.Branches[0], TargetBranch
}

func firstPushSeg(cmd string) (string, bool) {
	for _, s := range pushparse.Segments(cmd) {
		if pushparse.IsPushSeg(s) {
			return s, true
		}
	}
	return "", false
}

// MR 是 merge_requests 列表里用到的字段。
type MR struct {
	IID    int    `json:"iid"`
	State  string `json:"state"`
	Title  string `json:"title"`
	WebURL string `json:"web_url"`
}

func listMRs(ctx context.Context, cl *gitlab.Client, proj, branch, state string) []MR {
	ctx2, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	r := cl.GetJSON(ctx2, "/projects/"+url.PathEscape(proj)+"/merge_requests?state="+state+"&source_branch="+url.QueryEscape(branch))
	var out []MR
	if !r.OK || json.Unmarshal(r.Data, &out) != nil {
		return nil
	}
	return out
}

// target 是一次 push 的判定输入。
type target struct {
	cwd, branch, remote, proj, head string
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.HookEventName != "PostToolUse" {
		return hookio.Pass()
	}
	var warns []string
	cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: func(m string) { warns = append(warns, m) }})
	t, ok := resolve(ctx, c, cl, p)
	if !ok {
		if len(warns) > 0 {
			return hookio.Note(strings.Join(warns, "\n") + "\n")
		}
		return hookio.Pass()
	}
	return judge(ctx, c, cl, t)
}

// resolve 解析命令、取分支与远端、核主机。任一步不成 → ok=false（放行）。
func resolve(ctx context.Context, c *config.Config, cl *gitlab.Client, p *hookio.Payload) (target, bool) {
	cmd := p.Command()
	if !pushCmdRe.MatchString(cmd) {
		return target{}, false
	}
	if _, ok := c.Need("git"); !ok {
		return target{}, false
	}
	t, ok := parseTarget(ctx, c, cmd, p.Cwd)
	if !ok || t.branch == "" || t.branch == "HEAD" || isMain(ctx, c, t.cwd, t.branch) || !cl.Configured() {
		return t, false
	}
	remote, err := gitx.Run(ctx, c, t.cwd, "remote", "get-url", t.remote)
	if err != nil {
		return t, false
	}
	if t.proj, ok = cl.ForRemote(remote); !ok { // origin 不在 gitlab.url 主机上 → 零请求
		return t, false
	}
	return t, true
}

// parseTarget：判的是推的目标分支，不是当前分支（在 feature 分支上 `git push origin main` 不该报）。
// 远端名取 push 命令里写的那个，没写用配置 gitRemote。
func parseTarget(ctx context.Context, c *config.Config, cmd, cwd string) (target, bool) {
	t := target{cwd: cwdOf(c, cmd, cwd)}
	seg, ok := firstPushSeg(cmd)
	if !ok {
		return t, false
	}
	branch, kind := TargetBranchOf(cmd)
	if kind == TargetSkip {
		return t, false // 删分支 / 推 tag：不是本门的事
	}
	if kind == TargetCurrent { // 裸 `git push` / 只给 remote → 当前分支
		b, err := gitx.Run(ctx, c, t.cwd, "symbolic-ref", "--short", "-q", "HEAD")
		if err != nil {
			return t, false
		}
		branch = b
	}
	t.branch = strings.TrimPrefix(branch, "refs/heads/")
	t.remote = c.GitRemote()
	if pr := pushparse.ParseSeg(seg).Remote; remoteRe.MatchString(pr) {
		t.remote = pr
	}
	return t, true
}

// cwdOf：推的是哪个仓 —— 命令里带 -C 就用它（开头的 ~ 换成 home），否则用载荷 cwd，再否则进程 cwd。
func cwdOf(c *config.Config, cmd, cwd string) string {
	if m := dashCRe.FindStringSubmatch(cmd); m != nil {
		if strings.HasPrefix(m[1], "~") {
			return c.Home() + m[1][1:]
		}
		return m[1]
	}
	if cwd != "" {
		return cwd
	}
	wd, _ := os.Getwd()
	return wd
}

func isMain(ctx context.Context, c *config.Config, cwd, branch string) bool {
	for _, b := range append(c.DefaultBranches(ctx, cwd), "main", "master") {
		if b == branch {
			return true
		}
	}
	return false
}

// defaultBranch：远端默认分支名（配置 defaultBranch → <remote>/HEAD → main / master 里存在的那个）。
func defaultBranch(ctx context.Context, c *config.Config, cwd, remote string) (string, bool) {
	for _, b := range c.DefaultBranches(ctx, cwd) {
		if _, err := gitx.Run(ctx, c, cwd, "rev-parse", "--verify", remote+"/"+b); err == nil {
			return b, true
		}
	}
	return "", false
}

func judge(ctx context.Context, c *config.Config, cl *gitlab.Client, t target) hookio.Result {
	mrs := listMRs(ctx, cl, t.proj, t.branch, "opened")
	t.head = "(未知)"
	if h, err := gitx.Run(ctx, c, t.cwd, "rev-parse", "HEAD"); err == nil {
		t.head = h
		if len(h) > 8 {
			t.head = h[:8]
		}
	}
	if len(mrs) > 0 {
		return hookio.Block(openMessage(t, mrs))
	}
	// ── B 判据：没有 open MR 时，看这条分支是不是已经作废了 ──
	db, ok := defaultBranch(ctx, c, t.cwd, t.remote)
	if !ok {
		return hookio.Pass()
	}
	// 先把主干拉新，否则陈旧的远端 ref 会让「已经合进去的」看着还领先（假阳性）；拉不动就用现有 ref
	_, _ = gitx.Run(ctx, c, t.cwd, "fetch", "-q", t.remote, db)
	out, err := gitx.Run(ctx, c, t.cwd, "rev-list", "--count", t.remote+"/"+db+"..HEAD")
	if err != nil {
		return hookio.Pass()
	}
	ahead, _ := strconv.Atoi(out)
	if ahead == 0 {
		return hookio.Pass() // 全在主干里，没事
	}
	done := append(listMRs(ctx, cl, t.proj, t.branch, "merged"), listMRs(ctx, cl, t.proj, t.branch, "closed")...)
	if Verdict(false, len(done) > 0, ahead) != "stranded" {
		return hookio.Pass()
	}
	return hookio.Block(strandedMessage(t, done, ahead, db))
}

func strandedMessage(t target, done []MR, ahead int, db string) string {
	dl := make([]string, 0, len(done))
	for _, m := range done {
		dl = append(dl, "  !"+strconv.Itoa(m.IID)+" ["+m.State+"] "+m.Title+"\n     "+m.WebURL)
	}
	n := strconv.Itoa(ahead)
	return "⚠️ 判据提醒（不是错误，push 已正常完成）\n\n" +
		"🔴 **这条分支上的 MR 已经合并/关闭，你刚推的 " + n + " 个 commit 进不了主干。**\n\n" +
		strings.Join(dl, "\n") + "\n\n" +
		"**一条 MR 合并的那一刻，它的分支就作废了** —— 之后再推什么都只留在分支上。\n" +
		"「推上去了」（远端分支 sha 一致）在这里是成立的，但它回答不了「进主干了没有」。\n\n" +
		"**现在要做的**：\n" +
		"  1. 从这 " + n + " 个 commit 另开一条新分支、开新 MR 承接（commit 不会丢）\n" +
		"  2. 在回复里明确告诉用户：哪些改动还没进主干\n\n" +
		"核实命令（三层口径，别混用）：\n" +
		"  推上去了   git ls-remote --heads " + t.remote + " " + t.branch + "\n" +
		"  进主干了   git merge-base --is-ancestor " + t.head + " " + t.remote + "/" + db + "\n" +
		"  全交付了   git rev-list --count " + t.remote + "/" + db + ".." + t.branch + "\n"
}

func openMessage(t target, mrs []MR) string {
	lines := make([]string, 0, len(mrs))
	for _, m := range mrs {
		lines = append(lines, "  !"+strconv.Itoa(m.IID)+" "+m.Title+"\n     "+m.WebURL)
	}
	return "⚠️ 判据提醒（不是错误，push 已正常完成）\n\n" +
		"🔴 **这个分支上有开着的 MR，你刚刚改变了它的 sha。**\n\n" +
		strings.Join(lines, "\n") + "\n\n" +
		"GitLab 合并的是**点合那一刻的源分支 HEAD**。用户可能已经读过旧的 diff。\n\n" +
		"**现在必须做的**：在回复里明确告诉用户\n" +
		"  「" + t.branch + " 上的 MR sha 已变为 " + t.head + "，合并前请确认取的是最新的」\n\n" +
		"不说的后果：用户按读过的旧 diff 点合，而合进去的是新的 HEAD。\n"
}
