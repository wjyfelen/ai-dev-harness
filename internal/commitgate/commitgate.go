// Package commitgate 是「在 `git commit` 那一刻判定」类钩子的共享件（go-lint-guard、
// pkg-test-coverage-guard、quality-gate-guard、perf-selfcheck-guard、switch-default-guard 共用）。
//
// 这几个钩子都要同一条 commit 识别正则、同一套「记录-回判」的覆盖区间与状态文件读写；
// 各抄一份的结果是改一处漏四处（rules/always-on.md「多入口逻辑收拢」）。这里只收行为完全一致的部分，
// 各钩子独有的判据留在各自包里。
package commitgate

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

var (
	// commitHeadRe 允许环境变量前缀（`SKIP_XXX=1 git commit …`）；尾部「commit 后不接 `-` 或字母数字」由 IsCommit 显式判（RE2 无断言）。
	commitHeadRe = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?commit`)
	dashCRe      = regexp.MustCompile(`git\s+-C\s+(\S+)`)
	segSplitRe   = regexp.MustCompile(`[\n;]|&&|\|\||\|`)
)

// IsCommit 判命令里有没有真在执行的 `git commit`（`commit-tree` / `commit_x` 不算，引号里的 `echo "git commit"` 不算）。
func IsCommit(cmd string) bool {
	for _, loc := range commitHeadRe.FindAllStringIndex(cmd, -1) {
		if loc[1] >= len(cmd) || !isWordOrDash(cmd[loc[1]]) {
			return true
		}
	}
	return false
}

func isWordOrDash(b byte) bool {
	return b == '-' || b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// DashC 是命令里 `git -C <dir>` 的 dir；没有 → ""。
func DashC(cmd string) string {
	if m := dashCRe.FindStringSubmatch(cmd); m != nil {
		return m[1]
	}
	return ""
}

// Segments 按 `[\n;]|&&|\|\||\|` 切段（与 pushparse.Segments 不同：`|&` 也切）。
func Segments(cmd string) []string { return segSplitRe.Split(cmd, -1) }

// Resolve 解析路径：p 是绝对路径就用 p，否则接在 cwd（空 = "."）后面；结果 Clean。
func Resolve(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if cwd == "" {
		cwd = "."
	}
	abs, err := filepath.Abs(filepath.Join(cwd, p))
	if err != nil {
		return filepath.Join(cwd, p)
	}
	return abs
}

// Norm 是 realpath：解析软链（macOS 的 /tmp → /private/tmp）；失败原样返回。
func Norm(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// GitOK 跑 git，出错（含没配 git）返回 ""。
func GitOK(ctx context.Context, c *config.Config, dir string, args ...string) string {
	out, err := gitx.Run(ctx, c, dir, args...)
	if err != nil {
		return ""
	}
	return out
}

// RepoOf 是 `git -C <命令里的 -C 目录 或 cwd> rev-parse --show-toplevel`；取不到 → ""。
// -C 目录里的 `~/` 不展开（原样交给 git，等于取不到 → 放行）；要展开用 RepoOfTilde。
func RepoOf(ctx context.Context, c *config.Config, cwd, cmd string) string {
	return repoOf(ctx, c, cwd, DashC(cmd))
}

// RepoOfTilde 同 RepoOf，但 -C 目录开头的 `~/` 展开成 HOME（switch-default-guard 的口径）。
func RepoOfTilde(ctx context.Context, c *config.Config, cwd, cmd string) string {
	d := DashC(cmd)
	if strings.HasPrefix(d, "~/") {
		d = c.Home() + d[1:]
	}
	return repoOf(ctx, c, cwd, d)
}

func repoOf(ctx context.Context, c *config.Config, cwd, dashC string) string {
	start := cwd
	if dashC != "" {
		start = Resolve(cwd, dashC)
	}
	if start == "" {
		start = "."
	}
	return GitOK(ctx, c, start, "rev-parse", "--show-toplevel")
}

// LoadRuns 读一个会话的记录（JSON 数组），只留 keep 为真的条目；读不到 / 解析失败 → 空。
func LoadRuns[T any](path string, keep func(T) bool) []T {
	var all []T
	if !hookio.LoadJSON(path, &all) {
		return nil
	}
	out := all[:0]
	for _, r := range all {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

// SaveRuns 只留最新的 max 条后落盘（失败 fail-open，调用方忽略）。
func SaveRuns[T any](path string, runs []T, max int) error {
	if len(runs) > max {
		runs = runs[len(runs)-max:]
	}
	if runs == nil {
		runs = []T{}
	}
	return hookio.SaveJSON(path, runs)
}

// MtimeMs 是文件修改时间（毫秒，保留小数）。
func MtimeMs(fi os.FileInfo) float64 { return float64(fi.ModTime().UnixNano()) / 1e6 }

// ChangedGoDirs 是改动的 .go（工作区 + 暂存 + 未跟踪；vendor 除外）所在目录 → 该目录下改动文件的最新 mtime。
// norm 为真时目录做 realpath（go-lint-guard 的口径）。已删除的文件跳过。
func ChangedGoDirs(ctx context.Context, c *config.Config, repo string, norm bool) map[string]float64 {
	files := map[string]bool{}
	for _, args := range [][]string{{"diff", "HEAD", "--name-only"}, {"diff", "--cached", "--name-only"},
		{"ls-files", "--others", "--exclude-standard"}} {
		for _, f := range strings.Split(GitOK(ctx, c, repo, args...), "\n") {
			if strings.HasSuffix(f, ".go") && !strings.Contains(f, "/vendor/") {
				files[f] = true
			}
		}
	}
	out := map[string]float64{}
	for f := range files {
		abs := filepath.Join(repo, f)
		fi, err := os.Stat(abs)
		if err != nil {
			continue
		}
		d := filepath.Dir(abs)
		if norm {
			d = Norm(d)
		}
		if cur, ok := out[d]; !ok || MtimeMs(fi) > cur {
			out[d] = MtimeMs(fi)
		}
	}
	return out
}
