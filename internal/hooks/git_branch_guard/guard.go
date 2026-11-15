package git_branch_guard

import (
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

var (
	commitRe    = regexp.MustCompile(`\bgit\b[^\n]*\bcommit\b`)
	dashCRe     = regexp.MustCompile(`\bgit\s+-C\s+("[^"]+"|'[^']+'|\S+)`)
	cdRe        = regexp.MustCompile(`\bcd\s+("[^"]+"|'[^']+'|\S+)`)
	quoteEnds   = regexp.MustCompile(`^['"]|['"]$`)
	unsafeSidRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)
)

// guard 是一次调用的上下文。
type guard struct {
	ctx context.Context
	c   *config.Config
	dir string // 状态目录
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if _, ok := c.Need("git"); !ok { // 配置 commands.git / HARNESS_CMD_GIT；没配 = 本钩子关闭
		return hookio.Pass()
	}
	dir, ok := c.StateDir("branch-guard")
	if !ok {
		return hookio.Pass()
	}
	g := &guard{ctx: ctx, c: c, dir: dir}
	switch {
	case p.HookEventName == "PostToolUse" && (p.ToolName == "Write" || p.ToolName == "Edit"):
		g.onPostWriteEdit(p)
	case p.HookEventName == "PreToolUse" && p.ToolName == "Bash":
		return g.onPreBash(p)
	}
	return hookio.Pass()
}

func (g *guard) git(repo string, args ...string) string {
	out, err := gitx.Run(g.ctx, g.c, repo, args...)
	if err != nil {
		return ""
	}
	return out
}

func (g *guard) repoRoot(p string) string { return g.git(p, "rev-parse", "--show-toplevel") }
func (g *guard) branchOf(r string) string { return g.git(r, "rev-parse", "--abbrev-ref", "HEAD") }

// state 是会话状态：键为仓根 → 记录（branch / first_file / at），或 `primary-worktree@<仓>` → 1。
type state map[string]any

func (g *guard) stateFile(sid string) string {
	if sid == "" {
		sid = "nosession"
	}
	return filepath.Join(g.dir, unsafeSidRe.ReplaceAllString(sid, "_")+".json")
}

func (g *guard) readState(sid string) state {
	st := state{}
	if !hookio.LoadJSON(g.stateFile(sid), &st) || st == nil {
		return state{}
	}
	return st
}

func (g *guard) writeState(sid string, st state) { _ = hookio.SaveJSON(g.stateFile(sid), st) }

// ReposFromCommand 从命令里挖出候选仓目录：git -C <p> / cd <p>（各自按出现顺序），最后是 hook 的 cwd。
func ReposFromCommand(home, cmd, cwd string) []string {
	var out []string
	for _, re := range []*regexp.Regexp{dashCRe, cdRe} {
		for _, m := range re.FindAllStringSubmatch(cmd, -1) {
			p := quoteEnds.ReplaceAllString(m[1], "")
			if strings.HasPrefix(p, "~") {
				p = filepath.Join(home, p[1:])
			}
			out = append(out, p)
		}
	}
	if cwd != "" {
		out = append(out, cwd)
	}
	return out
}

func (g *guard) onPostWriteEdit(p *hookio.Payload) {
	fp := p.Input("file_path")
	if fp == "" {
		fp = p.Input("filePath")
	}
	if fp == "" {
		return
	}
	repo := g.repoRoot(filepath.Dir(fp))
	if repo == "" {
		return
	}
	br := g.branchOf(repo)
	if br == "" || br == "HEAD" { // detached（worktree 常见）不参与
		return
	}
	st := g.readState(p.SessionID)
	if st[repo] != nil { // 只记第一次
		return
	}
	st[repo] = map[string]any{"branch": br, "first_file": fp, "at": g.c.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	g.writeState(p.SessionID, st)
}

// isPrimaryWorktree：`git rev-parse --git-dir` 在主工作区返回 `.git`，在 worktree 里返回 `<主仓>/.git/worktrees/<名>`。
func (g *guard) isPrimaryWorktree(repo string) bool {
	d := g.git(repo, "rev-parse", "--git-dir")
	return d == ".git" || strings.HasSuffix(d, "/.git")
}

func recBranch(v any) (branch, firstFile string) {
	m, _ := v.(map[string]any)
	branch, _ = m["branch"].(string)
	firstFile, _ = m["first_file"].(string)
	return branch, firstFile
}

func (g *guard) onPreBash(p *hookio.Payload) hookio.Result {
	cmd := p.Command()
	if !commitRe.MatchString(cmd) {
		return hookio.Pass()
	}
	st := g.readState(p.SessionID)
	if len(st) == 0 { // 本轮没改过文件 → 无基线可比
		return hookio.Pass()
	}
	for _, cand := range ReposFromCommand(g.c.Home(), cmd, p.Cwd) {
		repo := g.repoRoot(cand)
		if repo == "" || st[repo] == nil {
			continue
		}
		return g.judgeRepo(p.SessionID, st, repo)
	}
	return hookio.Pass()
}

// judgeRepo 对一个有基线的仓下判定（遇到第一个有基线的仓就返回）。
func (g *guard) judgeRepo(sid string, st state, repo string) hookio.Result {
	now := g.branchOf(repo)
	if now == "" || now == "HEAD" {
		return hookio.Pass()
	}
	// 🔴 先查「有没有在共用仓的主工作区直接提交」——这一条比分支比对更根本。
	if r, hit := g.sharedPrimary(sid, st, repo, now); hit {
		return r
	}
	branch, first := recBranch(st[repo])
	if now == branch {
		return g.untrackedNote(repo)
	}
	// 不一致：分支在本轮中途被切走；拦一次就放过，避免「确认要提到当前分支」时死锁
	delete(st, repo)
	g.writeState(sid, st)
	return hookio.Deny(switchedReason(repo, branch, first, now, g.c.GitRemote()))
}

func (g *guard) sharedPrimary(sid string, st state, repo, now string) (hookio.Result, bool) {
	shared := false
	for _, n := range g.c.StringList("sharedRepos", nil, "HARNESS_SHARED_REPOS") {
		shared = shared || n == filepath.Base(repo)
	}
	if !shared || !g.isPrimaryWorktree(repo) {
		return hookio.Pass(), false
	}
	sig := "primary-worktree@" + repo
	if st[sig] != nil {
		return hookio.Pass(), false
	}
	st[sig] = 1
	g.writeState(sid, st)
	mb := g.c.DefaultBranches(g.ctx, repo)[0]
	return hookio.Deny(primaryReason(repo, now, g.git(repo, "rev-parse", "--git-dir"), g.c.GitRemote(), mb)), true
}

func (g *guard) untrackedNote(repo string) hookio.Result {
	var files []string
	for _, l := range strings.Split(g.git(repo, "ls-files", "--others", "--exclude-standard"), "\n") {
		if l != "" {
			files = append(files, l)
		}
	}
	if len(files) == 0 {
		return hookio.Pass()
	}
	shown := files
	if len(shown) > 12 {
		shown = shown[:12]
	}
	msg := "ℹ️ " + filepath.Base(repo) + " 还有 " + strconv.Itoa(len(files)) + " 个未跟踪新文件（" +
		"未提交的新文件会被另一个会话 reset 冲掉）：\n  " + strings.Join(shown, "\n  ")
	if len(files) > 12 {
		msg += "\n  …另 " + strconv.Itoa(len(files)-12) + " 个"
	}
	return hookio.SystemMessage(msg)
}

func primaryReason(repo, now, gitDir, r, mb string) string {
	return "🔴 这是**共用仓的主工作区**，多 agent 并发写会直接丢改动——不要在这里直接提交。\n\n" +
		"  仓库    " + repo + "\n" +
		"  分支    " + now + "\n" +
		"  git-dir " + gitDir + "   ← 主工作区（worktree 会是绝对路径）\n\n" +
		"正确做法：开 worktree 再改再提。\n\n" +
		"  git -C " + repo + " fetch " + r + " --quiet\n" +
		"  git -C " + repo + " worktree add <目录> -b <分支名> " + r + "/" + mb + "\n" +
		"  # 在 <目录> 里改 → commit → push → 提 MR → 删 worktree\n\n" +
		"**如果改动已经在主工作区了**（就像现在），先搬过去再提：\n\n" +
		"  git -C " + repo + " stash -u\n" +
		"  git -C " + repo + " worktree add <目录> -b <分支名> " + r + "/" + mb + "\n" +
		"  cd <目录> && git -C " + repo + " stash pop   # 注意 stash 属于主仓，pop 时指定 -C\n\n" +
		"确认就是要在主工作区提（例如只有你一个 agent 在动它）→ 原样重跑本命令即放行。"
}

func switchedReason(repo, branch, first, now, r string) string {
	return "🔴 这个仓的分支在本轮中途被切走了，现在 commit 会落在错误的分支上。\n\n" +
		"  仓库        " + repo + "\n" +
		"  改文件时在  " + branch + "   ← 你以为在这上面（首个改动 " + filepath.Base(first) + "）\n" +
		"  现在 HEAD 在 " + now + "          ← commit 会落到这里\n\n" +
		"多会话共用本地仓，另一个会话切了分支。**直接 commit 会把改动提到别人的分支上**，\n" +
		"而随后 `git push " + r + " " + branch + "` 会打印 Everything up-to-date（推的是那个 ref，HEAD 在别处），\n" +
		"于是「已推送」被误报成完成。\n\n" +
		"处置（三选一）：\n" +
		"  1. 切回去：git -C " + repo + " switch " + branch + "   然后重跑本命令\n" +
		"  2. 用 worktree 隔离：git -C " + repo + " worktree add <目录> " + branch + "\n" +
		"  3. 确认就是要提到 " + now + "：在命令里显式带上 git -C " + repo + " 并再跑一次（本门禁只拦第一次）"
}
