// Package knowledge_backfill_nudge 是 dev-flow ⑤ 关（知识回补）的机械触发。
//
// 触发时机：⑤ 关生效在「排查得出结论之后」，最接近的机械信号是**一轮回复结束**（Stop）。
// PostToolUse 记账（调查类调用 / 命中知识库），Stop 判定。
//
// 降噪三条同时成立才吵，一个会话最多吵一次：
//  1. 本会话累计 ≥ minProbes 次「调查类」工具调用
//  2. 知识仓（配置 knowledgeRepo）**一点没动**：所有 worktree 都干净，且会话开始后没有任何新 commit
//  3. 本会话还没吵过
//
// 判据看「任意本地分支的新 commit」而不是 main 的 HEAD：写知识走 worktree + MR 时主工作区的 main 在合入前完全不动，
// 只看 main 会把「已经写了、正在等合」误判成「没写」。
//
// 每轮结束落一行到 metrics.jsonl，只记计数不记内容。
//
// 可配置：knowledgeRepo / HARNESS_KNOWLEDGE_REPO（**没配则整个钩子关闭**，不记度量、不提醒）、
// probeCommandPattern / probeMcpPattern（什么算「调查类」调用，默认都不配 = 永不命中）、
// knowledgeHitPattern（读了哪些路径算「命中知识库」，默认 `<知识仓目录名>/`）。
// 状态目录 stateDir/knowledge-nudge；没配 stateDir → 关闭。
//
// 一律 fail-open。
package knowledge_backfill_nudge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "knowledge-backfill-nudge"

const (
	stateName = "knowledge-nudge" // 状态子目录名
	minProbes = 3
)

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash", "PostToolUse:mcp__.*", "Stop"}, Kind: registry.Blocking,
		Status: registry.Implemented, Run: run,
	})
}

// judge 是「调查类 / 命中知识库」判据。probe / mcp 为 nil = 永不命中。
type judge struct {
	probe, mcp, hit *regexp.Regexp
}

// newJudge 用知识仓目录名构造默认命中判据：仓名后必须紧跟 `/`（否则 `<知识仓>-old/x.md` 也会被当成命中）。
func newJudge(c *config.Config, dkName string) judge {
	return judge{
		probe: c.Regex("probeCommandPattern", nil, "HARNESS_PROBE_COMMAND_PATTERN", ""),
		mcp:   c.Regex("probeMcpPattern", nil, "HARNESS_PROBE_MCP_PATTERN", ""),
		hit:   c.Regex("knowledgeHitPattern", regexp.MustCompile(regexp.QuoteMeta(dkName)+`/`), "HARNESS_KNOWLEDGE_HIT_PATTERN", ""),
	}
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// classify 判这次工具调用算不算「调查」/「命中知识库」。
func (j judge) classify(toolName string, in map[string]any) (isProbe, isHit bool) {
	cmd := str(in, "command")
	target := str(in, "file_path") + " " + str(in, "path") + " " + cmd
	isProbe = (cmd != "" && j.probe != nil && j.probe.MatchString(cmd)) || (j.mcp != nil && j.mcp.MatchString(toolName))
	return isProbe, j.hit.MatchString(target)
}

// State 是会话状态（字段名固定，落盘格式）。
type State struct {
	Probes int   `json:"probes"`
	Hits   int   `json:"hits"`
	BaseTs int64 `json:"baseTs"`
	Nudged bool  `json:"nudged"`
}

// metric 是 metrics.jsonl 的一行（字段顺序固定）。
type metric struct {
	Sid    string `json:"sid"`
	Probes int    `json:"probes"`
	Hits   int    `json:"hits"`
	Hit    bool   `json:"hit"`
}

type env struct {
	c     *config.Config
	dk    string
	dir   string
	judge judge
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dk := c.Path("knowledgeRepo", "", "HARNESS_KNOWLEDGE_REPO")
	if dk == "" {
		return hookio.Pass() // 没配 knowledgeRepo → 整个钩子关闭
	}
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	e := env{c: c, dk: dk, dir: dir, judge: newJudge(c, filepath.Base(dk))}
	sp := hookio.SessionFile(dir, sessionID(p.SessionID))
	switch p.HookEventName {
	case "PostToolUse":
		e.record(ctx, p, sp)
		return hookio.Pass()
	case "Stop":
		return e.onStop(ctx, p, sp)
	}
	return hookio.Pass()
}

func sessionID(id string) string {
	if id == "" {
		return "nosid"
	}
	return id
}

func (e env) record(ctx context.Context, p *hookio.Payload, sp string) {
	isProbe, isHit := e.judge.classify(p.ToolName, p.ToolInput)
	if !isProbe && !isHit {
		return
	}
	var s State
	if !hookio.LoadJSON(sp, &s) {
		s = State{BaseTs: e.latestCommitTs(ctx)}
	}
	if isProbe {
		s.Probes++
	}
	if isHit {
		s.Hits++
	}
	_ = hookio.SaveJSON(sp, s) // 写不了就下次再来
}

func (e env) onStop(ctx context.Context, p *hookio.Payload, sp string) hookio.Result {
	var s State
	if !hookio.LoadJSON(sp, &s) {
		return hookio.Pass()
	}
	e.appendMetric(p.SessionID, s) // 先落度量 —— 与吵不吵无关
	if s.Nudged || s.Probes < minProbes {
		return hookio.Pass()
	}
	if _, err := os.Stat(e.dk); err != nil {
		return hookio.Pass()
	}
	if _, ok := e.c.Need("git"); !ok {
		return hookio.Pass() // 判「知识仓动没动」要 git；没配 → 判不了，不提醒
	}
	if e.anyWorktreeDirty(ctx) || e.latestCommitTs(ctx) > s.BaseTs {
		return hookio.Pass() // 已经在写了 / 本会话已经落过笔（含 worktree 分支）
	}
	s.Nudged = true
	_ = hookio.SaveJSON(sp, s)
	return hookio.Block(message(s, filepath.Base(e.dk)))
}

func (e env) appendMetric(sid string, s State) {
	b, err := json.Marshal(metric{Sid: cut(sid, 8), Probes: s.Probes, Hits: s.Hits, Hit: s.Hits > 0})
	if err != nil || os.MkdirAll(e.dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(e.dir, "metrics.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return // 度量失败不能影响主流程
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// latestCommitTs 是知识仓所有本地分支里最新的 commit 时间；取不到 → 0。
func (e env) latestCommitTs(ctx context.Context) int64 {
	out, err := gitx.Run(ctx, e.c, e.dk, "for-each-ref", "--sort=-committerdate", "--count=1",
		"--format=%(committerdate:unix)", "refs/heads")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(out, 10, 64)
	return n
}

func (e env) anyWorktreeDirty(ctx context.Context) bool {
	out, err := gitx.Run(ctx, e.c, e.dk, "worktree", "list", "--porcelain")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		wt, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		if st, err := gitx.Run(ctx, e.c, wt, "status", "--porcelain"); err == nil && st != "" {
			return true
		}
	}
	return false
}

func message(s State, dkName string) string {
	miss := ""
	if s.Hits == 0 {
		miss = "🔴 **一次都没命中知识库** —— 这轮的结论很可能就是它缺的那篇。"
	}
	return `⚠️ ⑤ 关判据提醒（不是错误）

本轮跑了 ` + strconv.Itoa(s.Probes) + ` 次调查类查询，读知识库 ` + strconv.Itoa(s.Hits) + ` 次，知识仓（` + dkName + `）一个字都没动。
` + miss + `

**判据**：这次搞清楚了一件下次还会被问到的事吗？是 → 就要落库，不等用户提醒。

  - **有代码改动** → 自测后关联 Draft 知识 MR，代码合入后按最新主干校准
  - **咨询 / 排障** → 先查正式区，有缺口查 Open MR（含 Draft）并回源验证
  - 提交前复查 Open MR，按知识点复用或新建；查询失败先暂停提交，禁止直写主干
  - GitLab 查询：harness tool knowledge-mrs [knowledge-id]
  - 误判过的结论要以「反例」形式一起写进去

判「不用落库」也行，但要说出理由（例如「这条知识仓里已经有了」）。
细则：知识仓自己的贡献约定 ／ docs/process/dev-flow.md §⑤`
}
