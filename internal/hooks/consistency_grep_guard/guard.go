package consistency_grep_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

const maxHitsPerRepo = 4 // 每个仓最多列 4 条，保证每个仓都有机会被扫到

var (
	// 🔴 允许环境变量前缀：`SKIP_XXX=1 git commit …` 是最常见的写法。
	// 结尾的 `commit(?![-\w])` 在 RE2 里没有断言，改由 IsCommitCmd 显式判下一个字符。
	commitRe    = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?commit`)
	dashCRe     = regexp.MustCompile(`\bgit\s+-C\s+("[^"]+"|'[^']+'|\S+)`)
	cdRe        = regexp.MustCompile(`\bcd\s+("[^"]+"|'[^']+'|\S+)`)
	quoteEnds   = regexp.MustCompile(`^['"]|['"]$`)
	digitsRe    = regexp.MustCompile(`^\d+$`)
	unsafeSidRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)
)

// IsCommitCmd 判命令里有没有真在执行的 `git commit`（`commit-tree` / `commit_x` 不算）。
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

type guard struct {
	ctx        context.Context
	c          *config.Config
	defaultRef map[string]string
}

func (g *guard) git(repo string, args ...string) string {
	out, err := gitx.Run(g.ctx, g.c, strings.TrimSpace(repo), args...)
	if err != nil {
		return ""
	}
	return out
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.HookEventName != "PreToolUse" || p.ToolName != "Bash" || !IsCommitCmd(p.Command()) {
		return hookio.Pass()
	}
	if _, ok := c.Need("git"); !ok { // 配置 commands.git / HARNESS_CMD_GIT；没配 = 本钩子关闭
		return hookio.Pass()
	}
	dir, ok := c.StateDir("consistency-guard")
	if !ok {
		return hookio.Pass()
	}
	g := &guard{ctx: ctx, c: c, defaultRef: map[string]string{}}
	repo := ""
	for _, cand := range ReposFromCommand(c.Home(), p.Command(), p.Cwd) {
		if repo = g.git(cand, "rev-parse", "--show-toplevel"); repo != "" {
			break
		}
	}
	if repo == "" {
		return hookio.Pass()
	}
	return g.judge(repo, sessionFile(dir, p.SessionID))
}

func sessionFile(dir, sid string) string {
	if sid == "" {
		sid = "nosession"
	}
	return filepath.Join(dir, unsafeSidRe.ReplaceAllString(sid, "_")+".json")
}

type hitGroup struct {
	kw   Keyword
	hits []string
}

func (g *guard) judge(repo, sf string) hookio.Result {
	seen := map[string]any{}
	if !hookio.LoadJSON(sf, &seen) || seen == nil { // 已拦过一次就放过，避免死锁
		seen = map[string]any{}
	}
	head := g.git(repo, "rev-parse", "HEAD")
	diff := g.git(repo, "diff", "HEAD")
	if diff == "" {
		diff = g.git(repo, "diff", "--cached")
	}
	if diff == "" {
		return hookio.Pass()
	}
	changed := map[string]bool{}
	for _, f := range strings.Split(g.git(repo, "diff", "HEAD", "--name-only"), "\n") {
		if f != "" {
			changed[f] = true
		}
	}
	kws := KeywordsFromDiff(diff)
	if len(kws) == 0 {
		return hookio.Pass()
	}
	sig := repo + "@" + head + "@" + sortedKeys(kws)
	if seen[sig] != nil {
		return hookio.Pass()
	}
	report := g.collect(repo, kws, changed)
	if len(report) == 0 {
		return hookio.Pass()
	}
	seen[sig] = 1
	_ = hookio.SaveJSON(sf, seen)
	return hookio.Deny(reason(report))
}

func sortedKeys(kws []Keyword) string {
	keys := make([]string, 0, len(kws))
	for _, k := range kws {
		keys = append(keys, k.KW)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

func (g *guard) collect(repo string, kws []Keyword, changed map[string]bool) []hitGroup {
	var extra []string
	for _, r := range g.c.PathList("consistencyExtraRepos", nil, "HARNESS_CONSISTENCY_EXTRA_REPOS") {
		if abs(r) != abs(repo) {
			extra = append(extra, r)
		}
	}
	var report []hitGroup
	for _, k := range kws {
		scope := []string{repo}
		if !k.LocalOnly {
			scope = append(scope, extra...)
		}
		if hits := g.grepRepos(scope, k.KW, changed); len(hits) > 0 {
			report = append(report, hitGroup{kw: k, hits: hits})
		}
	}
	return report
}

// ref 是附加仓的远端默认分支 ref：配置 defaultBranch → <remote>/HEAD → main / master 兜底。取不到 → ""。
func (g *guard) ref(repo string) string {
	if r, ok := g.defaultRef[repo]; ok {
		return r
	}
	r := g.c.GitRemote()
	ref := ""
	for _, b := range append(g.c.DefaultBranches(g.ctx, repo), "main", "master") {
		if g.git(repo, "rev-parse", "--verify", "-q", r+"/"+b) != "" {
			ref = r + "/" + b
			break
		}
	}
	g.defaultRef[repo] = ref
	return ref
}

// grepRepos：第一个是当前代码仓（扫工作区），其余是附加仓（扫远端默认分支）。限额按仓算。
func (g *guard) grepRepos(repos []string, kw string, changed map[string]bool) []string {
	var hits []string
	for i, repo := range repos {
		if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
			continue
		}
		hits = append(hits, g.grepOne(repo, i > 0, kw, changed)...)
	}
	return hits
}

func (g *guard) grepOne(repo string, isExtra bool, kw string, changed map[string]bool) []string {
	// 🔴 纯数字必须带词边界：-F 是定长匹配，关键词 `30` 会命中 `308`。用 git 自带的 -w。
	numeric := digitsRe.MatchString(kw)
	args := []string{"grep", "-n", "-I", "-F", "-e", kw}
	if numeric {
		args = []string{"grep", "-n", "-I", "-w", "-F", "-e", kw}
	}
	ref := ""
	if isExtra {
		if ref = g.ref(repo); ref == "" { // 取不到远端默认分支 → 判不了，跳过该仓
			return nil
		}
		args = append(args, ref)
	}
	var hits []string
	for _, line := range strings.Split(g.git(repo, append(args, "--")...), "\n") {
		shown, ok := hitLine(line, kw, ref, numeric, isExtra, changed)
		if !ok {
			continue
		}
		hits = append(hits, truncate(filepath.Base(repo)+"/"+shown, 160))
		if len(hits) >= maxHitsPerRepo {
			break
		}
	}
	return hits
}

// hitLine 把一行 git grep 输出变成展示串；该丢的（空行、只在日期里的数字、本次已改的文件）ok=false。
func hitLine(line, kw, ref string, numeric, isExtra bool, changed map[string]bool) (string, bool) {
	if line == "" || (numeric && IsOnlyInsideDate(line, kw)) {
		return "", false
	}
	shown := line
	if ref != "" && strings.HasPrefix(line, ref+":") { // 带 revision 时输出是 `<ref>:path:line:...`
		shown = line[len(ref)+1:]
	}
	if f := strings.SplitN(shown, ":", 2)[0]; !isExtra && changed[f] { // 本次已改的文件不报
		return "", false
	}
	return shown, true
}

// truncate 按字符截。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func reason(report []hitGroup) string {
	parts := make([]string, 0, len(report))
	for _, r := range report {
		lines := make([]string, 0, len(r.hits))
		for _, h := range r.hits {
			lines = append(lines, "      "+h)
		}
		parts = append(parts, "  ▸ 「"+r.kw.KW+"」—— "+r.kw.Why+"\n"+strings.Join(lines, "\n"))
	}
	return "🔴 本次改动动了这些东西，但**别的文件里还是旧的**。\n\n" +
		strings.Join(parts, "\n\n") + "\n\n" +
		"为什么拦在这里：「每次改完就查一致」不是可观测事件，那个触发点等于没有；\n" +
		"`git commit` 是唯一必然触发的边界。而**跑测试看不见过期注释和作废的测试意图**\n" +
		"（它们全绿），不能替代这项检查。\n\n" +
		"逐条读上面的命中，然后三选一：\n" +
		"  1. 该跟着改的 → 一起改了再提（代码/注释/文档/单测/知识库 五者一致）\n" +
		"  2. 确认无关（同名巧合、历史归档、反例记录）→ 原样重跑本命令即放行\n" +
		"  3. 属于别的需求范围 → 记下来另开分支（docs/process/change-scope.md）\n\n" +
		"执行口径：rules/always-on.md §4「每次改完就查五者一致」——反向 grep，不是自问"
}
