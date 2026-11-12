package pipeline_green_guard

import (
	"path/filepath"
	"regexp"
	"strings"
)

// 每段 push 实际跑在哪个目录。不能只认 `git -C`：`cd <dir> && git push` 形态下只看 hook 的 cwd，
// 会把推送记到会话工作目录那个仓的同名分支上。
var (
	segSplitRe = regexp.MustCompile(`[\n;]|&&|\|\||\|`)
	cdRe       = regexp.MustCompile(`^\s*\(*\s*cd\s+(\S+)\s*$`)
	pushRe     = regexp.MustCompile(`^\s*(?:\w+=\S+\s+)*git\s+(?:-C\s+\S+\s+)?push\b`)
	dashCRe    = regexp.MustCompile(`git\s+-C\s+(\S+)\s+push`)
	quoteEnds  = regexp.MustCompile(`^['"]|['"]$`)
	// QuickPushRe 是 PostToolUse 记账前的快速过滤。
	QuickPushRe = regexp.MustCompile(`(?:^|\s)git\s+(?:-C\s+\S+\s+)?push\b`)
)

// ResolveDir 把 cd / -C 的参数解析成绝对路径（`~` 展开到 home，相对路径按 base）。
func ResolveDir(home, base, d string) string {
	t := quoteEnds.ReplaceAllString(d, "")
	switch {
	case t == "~":
		return home
	case strings.HasPrefix(t, "~/"):
		return filepath.Join(home, t[2:])
	case filepath.IsAbs(t):
		return filepath.Clean(t)
	}
	return filepath.Join(base, t)
}

// Target 是一段 push 与它实际运行的目录。
type Target struct {
	Dir string
	Seg string
}

// PushTargets 按段跟踪 cd（含子 shell `(cd x && …)` 与 `cd -`），给每段 push 定目录；`git -C` 优先。
func PushTargets(home, cmd, cwd string) []Target {
	var out []Target
	dir := cwd
	if dir == "" {
		dir = "."
	}
	prev := dir
	for _, seg := range segSplitRe.Split(cmd, -1) {
		if m := cdRe.FindStringSubmatch(seg); m != nil {
			next := prev
			if m[1] != "-" {
				next = ResolveDir(home, dir, m[1])
			}
			prev, dir = dir, next
			continue
		}
		if !pushRe.MatchString(seg) {
			continue
		}
		d := dir
		if m := dashCRe.FindStringSubmatch(seg); m != nil {
			d = ResolveDir(home, dir, m[1])
		}
		out = append(out, Target{Dir: d, Seg: seg})
	}
	return out
}

var (
	gitSuffix = regexp.MustCompile(`\.git$`)
	httpPfx   = regexp.MustCompile(`^https?://`)
	sepRe     = regexp.MustCompile(`[:/]`)
)

// ProjectPathOf 是本门原有的 remote → `group/repo` 解析（运行时实际用 internal/gitlab 的同名函数，
// 这里保留以覆盖该形态）。
func ProjectPathOf(u string) string {
	s := gitSuffix.ReplaceAllString(strings.TrimSpace(u), "")
	if s == "" {
		return ""
	}
	if at := strings.Index(s, "@"); at >= 0 && !strings.HasPrefix(s, "http") {
		s = s[at+1:]
	}
	s = httpPfx.ReplaceAllString(s, "")
	loc := sepRe.FindStringIndex(s)
	if loc == nil {
		return ""
	}
	p := strings.TrimLeft(s[loc[0]+1:], "/")
	if !strings.Contains(p, "/") {
		return ""
	}
	return p
}

// Pipeline 是 GitLab 流水线回包里本门用到的字段。
type Pipeline struct {
	Status string `json:"status"`
	WebURL string `json:"web_url"`
}

var (
	okStatus   = map[string]bool{"success": true, "skipped": true, "manual": true}
	waitStatus = map[string]bool{"created": true, "waiting_for_resource": true, "preparing": true,
		"pending": true, "running": true, "scheduled": true}
)

// Verdict 是一个 sha 的全部流水线的判定：green / waiting / red / none。要求**每一条**都绿。
func Verdict(pipelines []Pipeline) (kind string, bad []Pipeline) {
	if len(pipelines) == 0 {
		return "none", nil
	}
	for _, p := range pipelines {
		if !okStatus[p.Status] {
			bad = append(bad, p)
		}
	}
	if len(bad) == 0 {
		return "green", nil
	}
	for _, p := range bad {
		if !waitStatus[p.Status] {
			return "red", bad // 红优先
		}
	}
	return "waiting", bad
}

// MR 是 GitLab MR 回包里本门用到的字段。
type MR struct {
	IID                 int    `json:"iid"`
	HasConflicts        bool   `json:"has_conflicts"`
	DetailedMergeStatus string `json:"detailed_merge_status"`
	MergeStatus         string `json:"merge_status"`
	WebURL              string `json:"web_url"`
}

var conflictStatus = map[string]bool{"conflict": true, "broken_status": true}

// MergeVerdict 判「可不可合」：conflict / checking / ok / none。`checking` 不等于没冲突。
func MergeVerdict(mrs []MR) (kind string, bad []MR) {
	if len(mrs) == 0 {
		return "none", nil
	}
	for _, m := range mrs {
		st := m.DetailedMergeStatus
		if st == "" {
			st = m.MergeStatus
		}
		if m.HasConflicts || conflictStatus[st] {
			bad = append(bad, m)
		}
	}
	if len(bad) > 0 {
		return "conflict", bad
	}
	for _, m := range mrs {
		if m.DetailedMergeStatus == "checking" {
			bad = append(bad, m)
		}
	}
	if len(bad) > 0 {
		return "checking", bad
	}
	return "ok", nil
}
