package stale_branch_answer_nudge

import (
	"context"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

var (
	unsafeName = regexp.MustCompile(`[^\w.-]`)
	anyRe      = regexp.MustCompile(`^`)
)

type state struct {
	Repos       map[string]bool `json:"repos"`
	ExplicitRef bool            `json:"explicitRef"`
	Nudged      bool            `json:"nudged"`
}

// Matcher 认业务仓：路径含 <codeRoot>/<仓>/…，仓名命中 Biz 且不命中 NonBiz。
type Matcher struct {
	Code   string
	Biz    *regexp.Regexp // 默认全收
	NonBiz *regexp.Regexp // nil = 不排除任何仓
}

func matcherOf(c *config.Config) Matcher {
	return Matcher{
		Code:   c.Path("codeRoot", "", "HARNESS_CODE_ROOT"),
		Biz:    c.Regex("businessRepoPattern", anyRe, "HARNESS_BUSINESS_REPO_PATTERN", ""),
		NonBiz: c.Regex("excludeRepoPattern", nil, "HARNESS_EXCLUDE_REPO_PATTERN", ""),
	}
}

// RepoOfPath 从路径里认出业务仓名；认不出 → ""。
//
// codeRoot 是字面路径：先转义再拼正则（`.`、`(` 等不当正则元字符）。
func (m Matcher) RepoOfPath(p string) string {
	if m.Code == "" || p == "" { // 没配 codeRoot → 不认任何仓
		return ""
	}
	re, err := regexp.Compile(regexp.QuoteMeta(strings.TrimRight(m.Code, "/")) + `/([^/]+)/`)
	if err != nil {
		return ""
	}
	sm := re.FindStringSubmatch(p)
	if sm == nil {
		return ""
	}
	if m.Biz.MatchString(sm[1]) && (m.NonBiz == nil || !m.NonBiz.MatchString(sm[1])) {
		return sm[1]
	}
	return ""
}

func statePath(dir, sid string) string {
	if sid == "" {
		sid = "nosid"
	}
	return filepath.Join(dir, unsafeName.ReplaceAllString(sid, "_")+".json")
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir("stale-branch")
	if !ok {
		return hookio.Pass()
	}
	sp := statePath(dir, p.SessionID)
	s := state{}
	hookio.LoadJSON(sp, &s)
	if s.Repos == nil {
		s.Repos = map[string]bool{}
	}
	m := matcherOf(c)
	if p.HookEventName != "Stop" {
		record(c, m, p, &s)
		_ = hookio.SaveJSON(sp, s)
		return hookio.Pass()
	}
	if s.Nudged || s.ExplicitRef {
		return hookio.Pass()
	}
	dirty := dirtyRepos(ctx, c, m.Code, s.Repos)
	if len(dirty) == 0 {
		return hookio.Pass()
	}
	s.Nudged = true
	_ = hookio.SaveJSON(sp, s)
	return hookio.Block(message(c, dirty))
}

// record：读工作区文件的三种形态 —— Read 的 file_path、Grep 的 path、Bash 里的裸路径。
func record(c *config.Config, m Matcher, p *hookio.Payload, s *state) {
	cmd := p.Command()
	if c.MainRefShowRe().MatchString(cmd) {
		s.ExplicitRef = true
	}
	for _, cand := range []string{p.Input("file_path"), p.Input("path"), cmd} {
		if repo := m.RepoOfPath(cand); repo != "" {
			s.Repos[repo] = true
		}
	}
}

type dirtyRepo struct{ repo, branch string }

// dirtyRepos 是停在非主干分支上的业务仓（按仓名排序）。没配 git → 判不了，不提醒。
func dirtyRepos(ctx context.Context, c *config.Config, code string, repos map[string]bool) []dirtyRepo {
	main := map[string]bool{}
	for _, b := range c.MainBranchNames() {
		main[b] = true
	}
	names := make([]string, 0, len(repos))
	for r := range repos {
		names = append(names, r)
	}
	sort.Strings(names)
	var out []dirtyRepo
	for _, r := range names {
		b, err := gitx.Run(ctx, c, filepath.Join(code, r), "rev-parse", "--abbrev-ref", "HEAD")
		if err == nil && b != "" && !main[b] {
			out = append(out, dirtyRepo{repo: r, branch: b})
		}
	}
	return out
}

func message(c *config.Config, dirty []dirtyRepo) string {
	names := make([]string, 0, len(dirty))
	at := make([]string, 0, len(dirty))
	for _, d := range dirty {
		names = append(names, d.repo)
		at = append(at, d.repo+"@"+d.branch)
	}
	r := c.GitRemote()
	return "⚠️ 判据提醒（不是错误）\n\n" +
		"🔴 这一轮读了 " + strings.Join(names, " / ") + " 的**工作区**代码，" +
		"而它停在非主干分支（" + strings.Join(at, "、") + "），" +
		"全程没出现过 `git show " + r + "/" + c.MainBranchNames()[0] + ":` 这种按 ref 的读法。\n" +
		"  如果刚才的结论是「线上/现状是怎样」，那依据可能来自**未合入的改动**。\n" +
		"  口径：答现状一律 `git show " + r + "/<主干>:<file>`；工作区只用来答「在途需求做了什么」。\n" +
		"  （判据出处：rules/always-on.md §1「代码证据以哪个 ref 为准」）\n"
}
