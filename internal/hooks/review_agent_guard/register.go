// Package review_agent_guard：改了 Go 代码要 push，本会话却没起过独立 reviewer → deny。
//
// 事件：PreToolUse，matcher Bash，只认 `git push`。`git push` 是代码离开本机的必经边界，在这里查一次。
//
// 判据（全部成立才拦，任一不成立放行）：
//
//	① 命令在命令位置上有 `git push`（引号里的不算），且不是删分支
//	② 要推的提交（上游..HEAD，--first-parent --no-merges：合 master 带进来的提交不算）改了非测试的 .go 文件
//	③ 本会话 transcript 里，对这些文件之一做过 Edit / Write / MultiEdit
//	④ 那次最早的编辑之后，没有**贴了规范清单**的 reviewer 调用（清单标记 reviewChecklistMark；
//	   🔴 没配标记 → 退化为「起过任意 reviewer 即可」）
//
// 🔴 ④ 故意只要求「最早那次编辑之后有过 review」：按 reviewer 结论改完再推是正常流程，本门管的是「一次都没起」。
//
// 配置：commands.git（没配 = 关闭）、reviewerPattern（没配 = 关闭，大小写不敏感）、reviewerTools（默认
// Agent,Task,Workflow）、reviewerSkillPattern（默认不认任何 skill）、reviewChecklistMark、reviewChecklistHint。
// 跳过：命令里写 `REVIEW_AGENT_GUARD_SKIP=<理由>`（理由非空）。一律 fail-open。
package review_agent_guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/transcript"
)

// Name 是钩子名。
const Name = "review-agent-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

const defaultHint = "读团队 review 清单全文（取法见配置 reviewChecklistHint）"

var (
	pushRe     = regexp.MustCompile(`(?:^|[\n;&|(]\s*)git(?:\s+-C\s+\S+)?\s+push\b`)
	deleteRe   = regexp.MustCompile(`\bpush\b[^\n;&|]*(?:--delete\b|\s-d\b|\s:\S)`)
	skipRe     = regexp.MustCompile(`\bREVIEW_AGENT_GUARD_SKIP=(?:"[^"]+"|'[^']+'|[^\s'"]+)`)
	singleQRe  = regexp.MustCompile(`'(?:[^'\\]|\\.)*'`)
	doubleQRe  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	gitCRe     = regexp.MustCompile(`git\s+-C\s+(\S+)`)
	cdRe       = regexp.MustCompile(`(?:^|[;&]\s*)cd\s+(\S+)`)
	editTools  = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true}
	defaultRev = []string{"Agent", "Task", "Workflow"}
)

// stripQuoted：引号内是数据不是命令（`grep "git push" f` 不算推送）。
func stripQuoted(cmd string) string {
	return doubleQRe.ReplaceAllString(singleQRe.ReplaceAllString(cmd, "''"), `""`)
}

// IsPush 判命令位置上有 `git push` 且不是删分支。
func IsPush(cmd string) bool {
	bare := stripQuoted(cmd)
	return pushRe.MatchString(bare) && !deleteRe.MatchString(bare)
}

// repoDir：推送目标仓 —— 命令里的 `git -C <dir>` 或 `cd <dir>` 优先，否则 cwd。
func repoDir(home, cmd, cwd string) string {
	m := gitCRe.FindStringSubmatch(cmd)
	if m == nil {
		m = cdRe.FindStringSubmatch(cmd)
	}
	if m == nil {
		return cwd
	}
	dir := m[1]
	if strings.HasPrefix(dir, "~/") {
		h := home
		if h == "" {
			h = "~"
		}
		dir = h + dir[1:]
	}
	dir = strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(dir, `"`), `'`), `"`), `'`)
	if dir == "" {
		return cwd
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	base := cwd
	if base == "" {
		base = "."
	}
	abs, err := filepath.Abs(filepath.Join(base, dir))
	if err != nil {
		return cwd
	}
	return abs
}

// GoFile 是要推的非测试 Go 文件。
type GoFile struct{ Abs, Rel string }

// pushedGoFiles：本次要推的、分支自己的提交改了哪些非测试 Go 文件。
func pushedGoFiles(ctx context.Context, c *config.Config, dir string) ([]GoFile, error) {
	top, err := gitx.Run(ctx, c, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	base, err := gitx.Run(ctx, c, dir, "rev-parse", "--verify", "-q", "@{u}")
	if err != nil {
		if base, err = mergeBase(ctx, c, dir); err != nil {
			return nil, err
		}
	}
	out, err := gitx.Run(ctx, c, dir, "log", "--first-parent", "--no-merges", "--format=", "--name-only", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []GoFile
	for _, f := range strings.Split(out, "\n") {
		if !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") || seen[f] {
			continue
		}
		seen[f] = true
		files = append(files, GoFile{Abs: filepath.Join(top, f), Rel: f})
	}
	return files, nil
}

// mergeBase：新分支无上游，以默认分支为界（远端名 / 主干名来自配置 gitRemote / defaultBranch）。
func mergeBase(ctx context.Context, c *config.Config, dir string) (string, error) {
	r := c.GitRemote()
	for _, b := range append(c.DefaultBranches(ctx, dir), "main", "master") {
		if mb, err := gitx.Run(ctx, c, dir, "merge-base", "HEAD", r+"/"+b); err == nil && mb != "" {
			return mb, nil
		}
	}
	return "", errNoBase
}

var errNoBase = errors.New("取不到默认分支")

// ToolUse 是 transcript 里的一次工具调用。
type ToolUse struct {
	Name  string
	Input map[string]any
}

// ToolUses 读 transcript 里 assistant 消息的 tool_use（只看 message.content 数组）。
func ToolUses(path string) []ToolUse {
	var uses []ToolUse
	for _, o := range transcript.Lines(path) {
		msg, _ := o["message"].(map[string]any)
		content, _ := msg["content"].([]any)
		for _, x := range content {
			m, _ := x.(map[string]any)
			if m == nil || m["type"] != "tool_use" {
				continue
			}
			name, _ := m["name"].(string)
			in, _ := m["input"].(map[string]any)
			uses = append(uses, ToolUse{Name: name, Input: in})
		}
	}
	return uses
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// Judge 是 reviewer 识别判据。
type Judge struct {
	Text   *regexp.Regexp // reviewerPattern
	Tools  map[string]bool
	Skills *regexp.Regexp // nil = 不认任何 skill
	Mark   string         // 空 = 不要求贴清单
}

// 判定结果：贴了清单的 reviewer / reviewer 但没贴清单 / 不是 reviewer。
const (
	kindNone    = ""
	kindSnippet = "snippet"
	kindBare    = "bare"
)

// ReviewKind 判一次工具调用算不算 reviewer。
func (j Judge) ReviewKind(u ToolUse) string {
	if u.Name == "Skill" {
		if j.Skills == nil || !j.Skills.MatchString(str(u.Input, "skill")) {
			return kindNone
		}
		return j.withMark()
	}
	if !j.Tools[u.Name] {
		return kindNone
	}
	text := str(u.Input, "description") + " " + str(u.Input, "prompt") + " " + str(u.Input, "script") + " " + str(u.Input, "name")
	if j.Mark != "" && strings.Contains(text, j.Mark) {
		return kindSnippet
	}
	if !j.Text.MatchString(text) {
		return kindNone
	}
	return j.withMark()
}

// withMark：没配清单标记 → 任意 reviewer 都算数；配了 → 没贴标记的算 bare。
func (j Judge) withMark() string {
	if j.Mark != "" {
		return kindBare
	}
	return kindSnippet
}

// Hit 是一次拦截：本会话改过的文件 + 是否「起过 reviewer 但都没贴清单」。
type Hit struct {
	Files      []string
	BareReview bool
}

func touches(goFiles []GoFile, p string) bool {
	if p == "" {
		return false
	}
	abs, err := filepath.Abs(p)
	for _, f := range goFiles {
		// worktree / 副本目录与推送仓路径不同：退到「以仓内相对路径结尾」比对
		if (err == nil && abs == f.Abs) || strings.HasSuffix(p, string(filepath.Separator)+f.Rel) {
			return true
		}
	}
	return false
}

// Unreviewed 返回 nil = 放行。
func (j Judge) Unreviewed(uses []ToolUse, goFiles []GoFile) *Hit {
	first := firstEdit(uses, goFiles)
	if first < 0 {
		return nil
	}
	bare := false
	for _, u := range uses[first+1:] {
		switch j.ReviewKind(u) {
		case kindSnippet:
			return nil
		case kindBare:
			bare = true
		}
	}
	return &Hit{Files: editedFiles(uses, goFiles), BareReview: bare}
}

func isGoEdit(u ToolUse, goFiles []GoFile) bool {
	return editTools[u.Name] && touches(goFiles, str(u.Input, "file_path"))
}

// firstEdit 是本会话对要推文件的最早一次编辑；没有 → -1。
func firstEdit(uses []ToolUse, goFiles []GoFile) int {
	for i, u := range uses {
		if isGoEdit(u, goFiles) {
			return i
		}
	}
	return -1
}

// editedFiles 是本会话改过的要推文件（按首次出现去重）。
func editedFiles(uses []ToolUse, goFiles []GoFile) []string {
	seen := map[string]bool{}
	var files []string
	for _, u := range uses {
		fp := str(u.Input, "file_path")
		if isGoEdit(u, goFiles) && !seen[fp] {
			seen[fp] = true
			files = append(files, fp)
		}
	}
	return files
}

func newJudge(c *config.Config) (Judge, bool) {
	text, ok := c.NeedRegex("reviewerPattern", "HARNESS_REVIEWER_PATTERN", "i")
	if !ok {
		return Judge{}, false
	}
	tools := map[string]bool{}
	for _, t := range c.StringList("reviewerTools", defaultRev, "HARNESS_REVIEWER_TOOLS") {
		tools[t] = true
	}
	return Judge{
		Text: text, Tools: tools,
		Skills: c.Regex("reviewerSkillPattern", nil, "HARNESS_REVIEWER_SKILL_PATTERN", ""),
		Mark:   c.String("reviewChecklistMark", "", "HARNESS_REVIEW_CHECKLIST_MARK"),
	}, true
}

// decide 走全链路；任一步出错 → nil（fail-open）。
func decide(ctx context.Context, c *config.Config, j Judge, cmd, cwd, transcriptPath string) *Hit {
	if !IsPush(cmd) || skipRe.MatchString(cmd) || transcriptPath == "" {
		return nil
	}
	goFiles, err := pushedGoFiles(ctx, c, repoDir(c.Home(), cmd, cwd))
	if err != nil || len(goFiles) == 0 {
		return nil
	}
	return j.Unreviewed(ToolUses(transcriptPath), goFiles)
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if _, ok := c.Need("git"); !ok {
		return hookio.Pass()
	}
	j, ok := newJudge(c)
	if !ok {
		return hookio.Pass()
	}
	cwd := p.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	hit := decide(ctx, c, j, p.Command(), cwd, p.TranscriptPath)
	if hit == nil {
		return hookio.Pass()
	}
	return hookio.Deny(reason(hit, j.Mark, c.String("reviewChecklistHint", defaultHint, "")))
}

func reason(h *Hit, mark, hint string) string {
	why := "🔴 本会话改了这些 Go 文件、要推上去，但一次独立 reviewer 都没起过（dev-flow ② 关）：\n  "
	if h.BareReview {
		why = "🔴 本会话改了这些 Go 文件、要推上去；起过 reviewer，但 prompt 里没有规范清单原文（缺「" + mark +
			"」），清单里的无条件动作没进 reviewer（dev-flow ② 关）：\n  "
	}
	files := h.Files
	if len(files) > 8 {
		files = files[:8]
	}
	return why + strings.Join(files, "\n  ") + "\n" +
		"下一步：① " + hint + "；" +
		"② 用 Agent 工具起 reviewer，把清单**原文**贴进 prompt（只写「cat 某文件」不算，门认的是 prompt 里的原文）；" +
		"③ 处理完结论再 push。\n" +
		"自己读 diff 不算 review。\n" +
		"确属不需要 review（纯回滚等）：在命令里加 REVIEW_AGENT_GUARD_SKIP=<理由> 重跑。"
}
