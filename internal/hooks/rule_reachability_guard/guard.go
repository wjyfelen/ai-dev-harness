package rule_reachability_guard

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
	// 在定规则的信号：无条件措辞，或显式写了「判据」
	ruleLangRe = regexp.MustCompile(`禁止|必须|一律|永远|不许|从此|判据`)
	// 已经回答了可达性 —— 放行。这条豁免让「规则 + 可达性一起写」自然通过。
	reachabilityRe = regexp.MustCompile(`触发时机|机械触发|机械门|已挂进|挂进|钩子|hooks\/|CI 门|每轮注入|self-test|可达|注册进|harness (?:hook|check) `)
	// 🔴 指名了一个真的机械载体 —— always-on.md 唯一认的一种答案（不含「每轮注入 / 可达」这类只证明看得见的措辞）。
	carrierRe = regexp.MustCompile(`机械门|机械触发|已挂进|挂进|注册进|钩子|hooks\/|ci\/|self-test|SKILL\.md|harness (?:hook|check) `)
	// 显式声明「这条做不成门」+ 理由。
	noGateDeclRe = regexp.MustCompile(`做不成门|做不了门|无法机械|不可静态判|不可机械判|确定性\s*[:：]?\s*❌|只能靠(?:注入|自觉|记性)`)
	// 本身就是可达载体的文件。🔴 always-on.md 不在此列。
	reachablePathRe = regexp.MustCompile(`(?:^|\/)SKILL\.md$|(?:^|\/)(?:ci|hooks)\/|(?:^|\/)internal\/(?:hooks|checks)\/`)
	alwaysOnRe      = regexp.MustCompile(`(?:^|\/)always-on\.md$`)
	plusFileRe      = regexp.MustCompile(`^\+\+\+ b\/(.+)$`)

	// 🔴 允许环境变量前缀；结尾的 `commit(?![-\w])` 改由 IsCommitCmd 显式判下一个字符。
	commitRe    = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?commit`)
	dashCRe     = regexp.MustCompile(`git\s+-C\s+("[^"]+"|'[^']+'|\S+)`)
	cdRe        = regexp.MustCompile(`(?:^|[\n;&|]\s*)cd\s+("[^"]+"|'[^']+'|[^\s;&|]+)`)
	quoteEnds   = regexp.MustCompile(`^['"]|['"]$`)
	repoNameRe  = regexp.MustCompile(`([^/:]+?)(?:\.git)?$`)
	unsafeSidRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)
)

// IsCommitCmd 判命令里有没有真在执行的 `git commit`（`commit-tree` 不算）。
func IsCommitCmd(cmd string) bool {
	for _, m := range commitRe.FindAllStringIndex(cmd, -1) {
		if e := m[1]; e == len(cmd) || !(cmd[e] == '-' || isWord(cmd[e])) {
			return true
		}
	}
	return false
}

func isWord(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// Hit 是一条「在定规则但没答可达性」的 .md 命中。
type Hit struct {
	File     string
	Line     string
	AlwaysOn bool
}

type block struct {
	file  string
	lines []string
}

// collectBlocks 把 diff 里每个 .md 非载体文件的新增行收起来（保序）。
func collectBlocks(diff string) []*block {
	var blocks []*block
	idx := map[string]*block{}
	file, reachable := "", false
	for _, raw := range strings.Split(diff, "\n") {
		if m := plusFileRe.FindStringSubmatch(raw); m != nil {
			file = m[1]
			reachable = !strings.HasSuffix(file, ".md") || reachablePathRe.MatchString(file)
			continue
		}
		if file == "" || reachable || !strings.HasPrefix(raw, "+") || strings.HasPrefix(raw, "+++") {
			continue
		}
		b := idx[file]
		if b == nil {
			b = &block{file: file}
			idx[file] = b
			blocks = append(blocks, b)
		}
		b.lines = append(b.lines, raw[1:])
	}
	return blocks
}

// Verdict 从 diff 里挑出「在定规则但没答可达性」的 .md 命中。
func Verdict(diff string) []Hit {
	var hits []Hit
	for _, b := range collectBlocks(diff) {
		joined := strings.Join(b.lines, "\n")
		if !ruleLangRe.MatchString(joined) { // 不是在定规则
			continue
		}
		ao := alwaysOnRe.MatchString(b.file)
		ok := reachabilityRe.MatchString(joined)
		if ao { // always-on 真源只认「机械载体」或「做不成门 + 理由」
			ok = carrierRe.MatchString(joined) || noGateDeclRe.MatchString(joined)
		}
		if ok {
			continue
		}
		first := ""
		if len(b.lines) > 0 {
			first = b.lines[0]
		}
		for _, l := range b.lines {
			if ruleLangRe.MatchString(l) {
				first = l
				break
			}
		}
		hits = append(hits, Hit{File: b.file, Line: truncate(strings.TrimSpace(first), 120), AlwaysOn: ao})
	}
	return hits
}

// truncate 按字符截。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// expandHome：钩子拿到的是 shell 展开之前的命令原文，`~` / `~/` 要自己展开（不展开 `$VAR`）。
func expandHome(home, p string) string {
	switch {
	case p == "~":
		if home != "" {
			return home
		}
		return p
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(home, p[2:])
	}
	return p
}

// RepoDirFromCmd 判「这条命令实际在哪个仓里提交」：`git -C <dir>` > 命令里的 `cd <dir>` > cwd。
func RepoDirFromCmd(home, cmd, cwd string) string {
	if m := dashCRe.FindStringSubmatch(cmd); m != nil {
		return expandHome(home, quoteEnds.ReplaceAllString(m[1], ""))
	}
	if m := cdRe.FindStringSubmatch(cmd); m != nil {
		return expandHome(home, quoteEnds.ReplaceAllString(m[1], ""))
	}
	if cwd == "" {
		return "."
	}
	return cwd
}

type guard struct {
	ctx context.Context
	c   *config.Config
}

func (g *guard) git(repo string, args ...string) string {
	out, err := gitx.Run(g.ctx, g.c, repo, args...)
	if err != nil {
		return ""
	}
	return out
}

func (g *guard) repoName(repo string) string {
	if m := repoNameRe.FindStringSubmatch(g.git(repo, "remote", "get-url", g.c.GitRemote())); m != nil {
		return m[1]
	}
	return filepath.Base(repo)
}

func abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

// isRuleRepo：配置 ruleRepos 的本地路径 / ruleRepoNames 的远端仓名（含 ruleRepos 的目录名），任一命中。
func (g *guard) isRuleRepo(top string) bool {
	paths := g.c.PathList("ruleRepos", nil, "HARNESS_RULE_REPOS")
	names := map[string]bool{}
	for _, n := range g.c.StringList("ruleRepoNames", nil, "HARNESS_RULE_REPO_NAMES") {
		names[n] = true
	}
	for _, p := range paths {
		if abs(p) == abs(top) {
			return true
		}
		names[filepath.Base(abs(p))] = true
	}
	return names[g.repoName(top)]
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.HookEventName != "PreToolUse" || p.ToolName != "Bash" || !IsCommitCmd(p.Command()) {
		return hookio.Pass()
	}
	if _, ok := c.Need("git"); !ok { // 配置 commands.git / HARNESS_CMD_GIT；没配 = 本钩子关闭
		return hookio.Pass()
	}
	dir, ok := c.StateDir("rule-reachability-guard")
	if !ok {
		return hookio.Pass()
	}
	g := &guard{ctx: ctx, c: c}
	top := g.git(RepoDirFromCmd(c.Home(), p.Command(), p.Cwd), "rev-parse", "--show-toplevel")
	if top == "" || !g.isRuleRepo(top) {
		return hookio.Pass()
	}
	diff := g.git(top, "diff", "--cached")
	if diff == "" {
		diff = g.git(top, "diff", "HEAD")
	}
	hits := Verdict(diff)
	if len(hits) == 0 {
		return hookio.Pass()
	}
	return remindOnce(dir, p.SessionID, top, hits)
}

func remindOnce(dir, sid, top string, hits []Hit) hookio.Result {
	if sid == "" {
		sid = "nosession"
	}
	sf := filepath.Join(dir, unsafeSidRe.ReplaceAllString(sid, "_")+".json")
	seen := map[string]any{}
	if !hookio.LoadJSON(sf, &seen) || seen == nil {
		seen = map[string]any{}
	}
	files := make([]string, 0, len(hits))
	body := make([]string, 0, len(hits))
	for _, h := range hits {
		files = append(files, h.File)
		body = append(body, "  ▸ "+h.File+"\n      新增："+h.Line)
	}
	sort.Strings(files)
	sig := top + "@" + strings.Join(files, ",")
	if seen[sig] != nil {
		return hookio.Pass()
	}
	seen[sig] = 1
	_ = hookio.SaveJSON(sf, seen)
	return hookio.Deny(reasonHead + "\n\n" + strings.Join(body, "\n") + "\n" + reasonTail)
}

const reasonHead = "🔴 常驻规则 §0.6：**这次往规则仓新增了判据，但那段文字里没说它什么时候会被看见。**"

const reasonTail = `
§0.6 的原问：「AI 会在什么时机、通过什么机制看见它？」
答案必须是下面这张表里的一种，**「以后有人会读到」不是答案**：

  常驻规则 rules/always-on.md        → 每轮注入
  钩子 harness hook <名>            → 动作发生那一刻机械触发（要注册进 settings.json + 登记页登记 + 带阳性对照的测试）
  CI 门 harness check <名>          → 每次 pipeline 机械触发（要被 CI 配置以 harness check <名> 调用）
  skill SKILL.md                    → 命中触发词时载入（description 要覆盖真实触发语）
  「必然会被打开的文件」里的就地判据 → 判据写在改这件事必须打开的那个文件里

三选一：
  1. 补上可达性 → 在这段里写清触发时机与机制，或同时把判据落到上表的机械载体，再提
  2. 它本来就在可达载体上（改的是 always-on 真源 / SKILL / ci / hooks）
     → 那本门不该命中，是判据太宽，报一声我来收窄
  3. 确认这段只是叙述/反例/历史归档，不是新判据 → 原样重跑本命令即放行

为什么拦在这里：§0.6 每轮都在上下文里，仍可能先写文档后补可达性。
只补判据 = 把下限交还给「记不记得」。判据出处：rules/always-on.md §0.6 · docs/process/ai-facing.md`
