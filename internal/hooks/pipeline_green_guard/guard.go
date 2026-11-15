// Package pipeline_green_guard：「做完」的判据是流水线绿，不是 push 成功。
//
// 事件：PostToolUse:Bash 记下本会话 push 过哪些（项目, 分支, sha）；Stop 时去查它们的流水线与 MR 可合性。
//
// 为什么放在 Stop：流水线晚于 push 才出结果，没有任何事件会在它出结果时把 AI 叫回来；
// Stop 是唯一落在「要交付」那一刻的机械事件。
//
// 判据（缺一不可）：
//
//	① 同一个 sha 的**每一条**流水线都要绿 —— 分支流水线和 MR 流水线是两条，可能一绿一红。
//	② running / pending 不算绿，要接着等。
//	③ 查不到状态 ≠ 绿：token 失效、API 报错时拦一次并说清是查不到。
//	④ 流水线绿但 MR 有冲突，同样不算做完；checking 不等于没冲突。
//
// 逃生门：同一个（项目, sha）最多拦 3 次，之后放行并在文案里写明「未验证」。
// fail-open：未启用 / 没配 stateDir / 没配 gitlab.url 或 token / origin 主机不是 gitlab.url 主机
// / 不是 git 仓 / 没有 push 记录 / 载荷解析失败，一律放行。GitLab 访问统一走 internal/gitlab。
package pipeline_green_guard

import (
	"context"
	"encoding/json"
	"net/url"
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
const Name = "pipeline-green-guard"

const (
	maxBlocks = 3
	freshFor  = 90 * time.Second // push 后这么久内还查不到流水线，算「还没起来」而不是「没有 CI」
	maxPushes = 40
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		UsesGitLab: true,
		Probe:      &registry.NetProbe{Payloads: []string{"post-bash-push-main", "stop"}},
		Run:        run,
	})
}

// push 是一条记账：本会话推过的（项目, 分支, sha）。
type push struct {
	Proj string `json:"proj"`
	Br   string `json:"br"`
	Sha  string `json:"sha"`
	Ts   int64  `json:"ts"` // 毫秒
}

type state struct {
	Pushes []push         `json:"pushes"`
	Blocks map[string]int `json:"blocks"`
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir("pipeline-green")
	if !ok {
		return hookio.Pass()
	}
	sp := hookio.SessionFile(dir, p.SessionID)
	var warns []string // origin 主机不一致时 internal/gitlab 说的那一行（记录档：stderr + exit 0）
	cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: func(m string) { warns = append(warns, m) }})
	switch p.HookEventName {
	case "PostToolUse":
		record(ctx, c, cl, p, sp)
		if len(warns) > 0 {
			return hookio.Note(strings.Join(warns, "\n") + "\n")
		}
		return hookio.Pass()
	case "Stop":
		return judge(ctx, c, cl, sp)
	}
	return hookio.Pass()
}

func loadState(sp string) state {
	st := state{}
	hookio.LoadJSON(sp, &st)
	if st.Blocks == nil {
		st.Blocks = map[string]int{}
	}
	return st
}

// ── 记账侧 ──

func record(ctx context.Context, c *config.Config, cl *gitlab.Client, p *hookio.Payload, sp string) {
	cmd := p.Command()
	if p.ToolName != "Bash" || !QuickPushRe.MatchString(cmd) {
		return
	}
	if _, ok := c.Need("git"); !ok {
		return
	}
	st := loadState(sp)
	for _, t := range PushTargets(c.Home(), cmd, p.Cwd) {
		st.Pushes = recordTarget(ctx, c, cl, t, st.Pushes)
	}
	if len(st.Pushes) > maxPushes {
		st.Pushes = st.Pushes[len(st.Pushes)-maxPushes:]
	}
	_ = hookio.SaveJSON(sp, st)
}

func recordTarget(ctx context.Context, c *config.Config, cl *gitlab.Client, t Target, pushes []push) []push {
	repo, err1 := gitx.Run(ctx, c, t.Dir, "rev-parse", "--show-toplevel")
	cur, err2 := gitx.Run(ctx, c, t.Dir, "rev-parse", "--abbrev-ref", "HEAD")
	remote, err3 := pushRemoteURL(ctx, c, t)
	if err1 != nil || err2 != nil || err3 != nil {
		return pushes
	}
	// origin 主机不是 gitlab.url 主机 → 不归本门管，不记账
	proj, ok := cl.ForRemote(remote)
	if !ok {
		return pushes
	}
	for _, br := range pushparse.PushedBranches(t.Seg, cur) {
		sha, err := gitx.Run(ctx, c, repo, "rev-parse", br)
		if err != nil || sha == "" {
			continue
		}
		pushes = dropPush(pushes, proj, br)
		pushes = append(pushes, push{Proj: proj, Br: br, Sha: sha, Ts: c.Now().UnixMilli()})
	}
	return pushes
}

// pushRemoteURL 是这条 push 实际推往的远端地址：命令里写了远端就用它（远端名 → get-url；直接写 URL → 原样），
// 没写才回落配置的远端名。push 到 fork 时记的是 fork，不会拿 origin 去查流水线。
func pushRemoteURL(ctx context.Context, c *config.Config, t Target) (string, error) {
	r := pushparse.ParseSeg(t.Seg).Remote
	if strings.Contains(r, "://") || strings.Contains(r, "@") {
		return r, nil
	}
	if r == "" {
		r = c.GitRemote()
	}
	return gitx.Run(ctx, c, t.Dir, "remote", "get-url", r)
}

func dropPush(pushes []push, proj, br string) []push {
	out := pushes[:0]
	for _, x := range pushes {
		if x.Proj != proj || x.Br != br {
			out = append(out, x)
		}
	}
	return out
}

// ── 判定侧 ──

// report 收集 Stop 时的问题行与最坏等级（green < waiting < unknown < red）。
type report struct {
	lines []string
	worst int
}

const (
	rankGreen = iota
	rankWaiting
	rankUnknown
	rankRed
)

func (r *report) bump(rank int, line string) {
	if rank > r.worst {
		r.worst = rank
	}
	r.lines = append(r.lines, line)
}

func judge(ctx context.Context, c *config.Config, cl *gitlab.Client, sp string) hookio.Result {
	st := loadState(sp)
	if len(st.Pushes) == 0 || !cl.Configured() {
		return hookio.Pass()
	}
	rep := &report{}
	for _, p := range st.Pushes {
		if st.Blocks[sig(p)] < maxBlocks {
			checkPipelines(ctx, c, cl, p, rep)
		}
	}
	for _, p := range st.Pushes {
		if st.Blocks[sig(p)] < maxBlocks { // 与流水线同一个上限，否则冲突 MR 会无限拦下去
			checkMergeable(ctx, cl, p, rep)
		}
	}
	if len(rep.lines) == 0 {
		return hookio.Pass()
	}
	capped := countBlock(&st)
	_ = hookio.SaveJSON(sp, st)
	return hookio.Block(message(rep, capped))
}

// countBlock 给本会话每条推送的拦截计数 +1，返回是否有一条已拦到上限。
func countBlock(st *state) bool {
	for _, p := range st.Pushes {
		st.Blocks[sig(p)]++
	}
	capped := false
	for _, n := range st.Blocks {
		capped = capped || n >= maxBlocks
	}
	return capped
}

func sig(p push) string { return p.Proj + "@" + p.Sha }

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func checkPipelines(ctx context.Context, c *config.Config, cl *gitlab.Client, p push, rep *report) {
	head := "  " + p.Proj + " " + p.Br + " " + short(p.Sha) + " —— "
	r := cl.GetJSON(ctx, "/projects/"+url.PathEscape(p.Proj)+"/pipelines?sha="+url.QueryEscape(p.Sha)+"&per_page=20")
	var list []Pipeline
	if r.OK && json.Unmarshal(r.Data, &list) != nil {
		r.OK, r.Err = false, "bad json"
	}
	if !r.OK {
		rep.bump(rankUnknown, head+"查不到（"+r.Err+"）")
		return
	}
	kind, bad := Verdict(list)
	switch kind {
	case "none":
		if c.Now().UnixMilli()-p.Ts < freshFor.Milliseconds() {
			rep.bump(rankWaiting, head+"流水线还没起来（push 不到 90 秒）")
		} // 久了还没有 = 这个仓大概没挂 CI，放行
	case "red", "waiting":
		rank := rankWaiting
		if kind == "red" {
			rank = rankRed
		}
		for _, b := range bad {
			rep.bump(rank, head+b.Status+"  "+b.WebURL)
		}
	}
}

func checkMergeable(ctx context.Context, cl *gitlab.Client, p push, rep *report) {
	q := "/projects/" + url.PathEscape(p.Proj) + "/merge_requests?state=opened&source_branch=" + url.QueryEscape(p.Br)
	r := cl.GetJSON(ctx, q)
	var mrs []MR
	if r.OK && json.Unmarshal(r.Data, &mrs) != nil {
		r.OK, r.Err = false, "bad json"
	}
	if !r.OK {
		rep.bump(rankUnknown, "  "+p.Proj+" "+p.Br+" —— 可合性查不到（"+r.Err+"）")
		return
	}
	kind, bad := MergeVerdict(mrs)
	for _, m := range bad {
		if kind == "conflict" {
			rep.bump(rankRed, "  "+p.Proj+" !"+strconv.Itoa(m.IID)+" —— 🔴 有冲突，合不进去  "+m.WebURL)
		} else {
			rep.bump(rankWaiting, "  "+p.Proj+" !"+strconv.Itoa(m.IID)+" —— 可合性 GitLab 还在算（checking，不等于没冲突）")
		}
	}
}

func message(rep *report, capped bool) string {
	what, action := "**流水线状态查不到**", "🔴 **查不到 ≠ 绿**。先修查询通道（token 过期就换），\n再判定。静默当成绿，输出和真绿一模一样。"
	switch rep.worst {
	case rankRed:
		what = "**流水线是红的**"
		action = "去看失败的 job 日志，判清是「我的代码」还是「环境/门禁配置」，然后修或说明。\n" +
			"**不许**在回答里写「已推送 / 已完成」——push 成功不是做完。"
	case rankWaiting:
		what = "**流水线还没跑完**"
		action = "用 Monitor 真的等它出终态（别 sleep 轮询），拿到 success 再交付：\n" +
			"      Monitor({command: '<轮询到终态就退出的脚本>', description: '流水线终态'})"
	}
	capNote := ""
	if capped {
		capNote = "\n⚠️ 这一条已经拦到上限（" + strconv.Itoa(maxBlocks) + " 次），本轮之后不再拦。\n" +
			"**但它仍然没验证过**——交付时必须写明「流水线未确认」，不许写成已完成。\n"
	}
	return "⚠️ 判据提醒（不是错误）\n\n" +
		"🔴 「做完」的判据是**流水线绿**，不是 push 成功。现在 " + what + "：\n\n" +
		strings.Join(rep.lines, "\n") + "\n\n" + action + "\n\n" +
		"为什么拦在这里：push 成功、`ls-remote` 比对 sha 一致都不是终点；\n" +
		"流水线晚于 push 才出结果，没有别的事件会在那时把你叫回来。\n" + capNote +
		"判据出处：rules/always-on.md §2c\n"
}
