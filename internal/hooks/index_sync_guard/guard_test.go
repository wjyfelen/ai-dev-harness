package index_sync_guard

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 测试注入的示例配置。
const memPat = `\.claude\/projects\/[^/]+\/memory\/`

var (
	R = NewDraftRes("drafts", `[\w-]+`)
	M = NewMemRes(memPat, "MEMORY.md")
)

type ck struct {
	name string
	ok   bool
}

func report(t *testing.T, cs []ck) {
	t.Helper()
	for _, c := range cs {
		if !c.ok {
			t.Error(c.name)
		}
	}
}

// 用例表。
func TestCandIndexPathOf(t *testing.T) {
	rel, _ := filepath.Abs("drafts/README.md")
	report(t, []ck{
		// @positive-control: 绝对路径不许吃掉前导斜杠
		{"阳性对照：绝对路径不许吃掉前导斜杠", CandIndexPathOf("/a/b/drafts/item-a/rule.md", R) == "/a/b/drafts/README.md"},
		{"相对路径要绝对化", CandIndexPathOf("drafts/item-a/rule.md", R) == rel},
		{"不是草稿文件 → 空", CandIndexPathOf("domains/order/api.md", R) == ""},
		{"草稿根目录下的 md 不算草稿子目录", CandIndexPathOf("drafts/foo.md", R) == ""},
		{"没配 draftDir → 空", CandIndexPathOf("/a/drafts/x/y.md", nil) == ""},
	})
}

// 端到端夹具：真 git 仓验 MakeReadFile（工作区与 origin/main 的 blob 取并集）。
func TestMakeReadFile(t *testing.T) {
	fx := testkit.NewFixture(t)
	repo, _ := filepath.EvalSymlinks(fx.Repo)
	idx := filepath.Join(repo, "drafts", "README.md")
	must(t, os.MkdirAll(filepath.Dir(idx), 0o700))
	must(t, os.WriteFile(idx, []byte("| item-a | 已登记 |\n"), 0o600))
	fx.Git(t, "add", "-A")
	fx.Git(t, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "idx")
	fx.Git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	must(t, os.WriteFile(idx, []byte("| item-z |\n"), 0o600))
	c := config.Load(config.Options{Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf,
		"HARNESS_CMD_GIT": "git"}, Home: fx.Home, Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Env: fx.GitEnv}})
	rf := MakeReadFile(context.Background(), c, R)
	s1, _ := rf(idx)
	must(t, os.WriteFile(idx, []byte("| item-b | 刚写的 |\n"), 0o600))
	s2, _ := rf(idx)
	_, okNope := rf(filepath.Join(repo, "drafts", "NOPE.md"))
	noGit := MakeReadFile(context.Background(), config.Load(config.Options{Env: map[string]string{"HOME": fx.Home,
		"HARNESS_HOOKS_CONFIG": fx.EmptyConf}, Home: fx.Home}), R)
	s4, _ := noGit(idx)
	report(t, []ck{
		{"阳性对照：工作区没有但 origin/main 有 → 读得到", strings.Contains(s1, "item-a")},
		{"工作区有、origin/main 没有 → 也读得到", strings.Contains(s2, "item-b")},
		{"两边都没有 → 读不到", !strings.Contains(s2, "item-c")},
		{"不存在的路径 → 读不到", !okNope},
		{"没配 git → 只读工作区那份", strings.Contains(s4, "item-b") && !strings.Contains(s4, "item-a")},
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func toolUse(name string, input map[string]any) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "name": name, "input": input}}}}
}

func has(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestExtractTouched(t *testing.T) {
	const memp = "/home/u/.claude/projects/-home-u/memory/feedback_foo.md"
	grab := func(name string, in map[string]any) []string {
		return ExtractTouched([]map[string]any{toolUse(name, in)}, R, M)
	}
	report(t, []ck{
		{"阳性对照：Read 的 file_path 不算写", !has(grab("Read", map[string]any{"file_path": memp}), memp)},
		{"阳性对照：stat 命令里的路径提及不算写", !has(grab("Bash", map[string]any{"command": "stat " + memp}), memp)},
		{"Write 算写", has(grab("Write", map[string]any{"file_path": memp}), memp)},
		{"Edit 算写", has(grab("Edit", map[string]any{"file_path": memp}), memp)},
		{"Bash 重定向写入目标算写", has(grab("Bash", map[string]any{"command": "cat > " + memp + " <<'EOF'\nEOF"}), memp)},
		{"草稿目录的重定向也算写", has(grab("Bash", map[string]any{"command": "echo x >> k/drafts/a/b.md"}), "k/drafts/a/b.md")},
		{"两条判据都没配 → 只认写类工具", len(ExtractTouched([]map[string]any{toolUse("Bash", map[string]any{"command": "cat > " + memp})}, nil, nil)) == 0},
	})
}

func TestAlreadyReminded(t *testing.T) {
	dir := t.TempDir()
	report(t, []ck{
		{"同一会话第一次 → 要提醒", !AlreadyReminded(dir, "s1", 1)},
		{"同一会话第二次 → 不再提醒", AlreadyReminded(dir, "s1", 2)},
		{"另一会话 → 要提醒", !AlreadyReminded(dir, "s2", 3)},
	})
}

func TestVerdict(t *testing.T) {
	const (
		mem  = "/home/u/.claude/projects/-home-u/memory/feedback_foo.md"
		idx  = "/home/u/.claude/projects/-home-u/memory/MEMORY.md"
		cand = "/home/u/src/knowledge/drafts/item-b/rule-foo.md"
		cidx = "/home/u/src/knowledge/drafts/README.md"
	)
	empty := func(string) (string, bool) { return "", true }
	text := func(s string) ReadFunc { return func(string) (string, bool) { return s, true } }
	missing := func(string) (string, bool) { return "", false }
	mt := func(idxM, itemM float64) MtimeFunc {
		return func(f string) (float64, bool) {
			if strings.HasSuffix(f, "MEMORY.md") {
				return idxM, true
			}
			return itemM, true
		}
	}
	noMt := func(string) (float64, bool) { return 0, false }
	cases := []struct {
		name  string
		files []string
		read  ReadFunc
		mtime MtimeFunc
		want  int
	}{
		// @positive-control: memory 追加了内容，索引行没动
		{"memory 改了索引没跟 → 提醒", []string{mem}, empty, nil, 1},
		{"memory 与索引一起改 → 放行", []string{mem, idx}, empty, nil, 0},
		{"索引比条目新（脚本改的，touched 认不出）→ 放行", []string{mem}, empty, mt(200, 100), 0},
		{"索引比条目旧 → 仍要提醒", []string{mem}, empty, mt(100, 200), 1},
		{"拿不到 mtime → 退回原判据（提醒）", []string{mem}, empty, noMt, 1},
		{"只改 MEMORY.md → 放行", []string{idx}, empty, nil, 0},
		// @positive-control: 草稿写完没登记索引
		{"草稿未登记 → 提醒", []string{cand}, text("（索引里没有这个 id）"), nil, 1},
		{"草稿已在索引里 → 放行", []string{cand}, text("| [item-b](item-b/) | …"), nil, 0},
		{"草稿与索引一起改 → 放行", []string{cand, cidx}, empty, nil, 0},
		{"索引读不到 → fail-open 放行", []string{cand}, missing, nil, 0},
		{"两处都漏 → 两条提醒", []string{mem, cand}, empty, nil, 2},
		{"无关文件 → 放行", []string{"/home/u/src/foo/main.go"}, empty, nil, 0},
		{"空输入 → 放行", nil, empty, nil, 0},
	}
	for _, tc := range cases {
		if got := len(Verdict(tc.files, tc.read, tc.mtime, R, M)); got != tc.want {
			t.Errorf("%s：期望 %d 实得 %d", tc.name, tc.want, got)
		}
	}
	report(t, []ck{
		{"没配 draftDir → 判据 ② 不生效", len(Verdict([]string{cand}, empty, nil, nil, nil)) == 0},
		{"没配 memoryPathPattern → 判据 ① 不生效", len(Verdict([]string{mem}, empty, nil, R, nil)) == 0},
		{"memoryIndexName 空 → nil", NewMemRes(memPat, "") == nil},
		{"dirPat 用了 RE2 不支持的断言 → 不生效（不 panic）", NewMemRes(`(?!x)memory\/`, "MEMORY.md") == nil},
		{"draftDir 前后斜杠被剥掉", NewDraftRes("/drafts/", `[\w-]+`).Dir == "drafts"},
	})
}

// RE2 改写对照：`${dirPat}(?!MEMORY.md$)[^/]+\.md$` → 捕获尾段再判不等于索引名。
func TestMemFileLookaheadRewrite(t *testing.T) {
	for f, want := range map[string]bool{
		"/h/.claude/projects/p/memory/a.md":         true,
		"/h/.claude/projects/p/memory/MEMORY.md":    false,
		"/h/.claude/projects/p/memory/MEMORY.md.md": true,
		"/h/.claude/projects/p/memory/x/a.md":       false,
		"/h/.claude/projects/p/memory/a.txt":        false,
	} {
		if got := M.FileMatch(f); got != want {
			t.Errorf("FileMatch(%q)：期望 %v 实得 %v", f, want, got)
		}
	}
}

// 端到端：transcript 里 Write 了 memory 条目而没动索引 → Stop 提醒一次；stop_hook_active / 第二次放行。
func TestRunEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	memDir := filepath.Join(fx.Home, ".claude", "projects", "p", "memory")
	must(t, os.MkdirAll(memDir, 0o700))
	item := filepath.Join(memDir, "a.md")
	tr := filepath.Join(fx.Root, "t.jsonl")
	b, _ := json.Marshal(toolUse("Write", map[string]any{"file_path": item}))
	must(t, os.WriteFile(tr, append(b, '\n'), 0o600))
	c := config.Load(config.Options{Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf,
		"HARNESS_HOOKS_ENABLE": Name, "HARNESS_STATE_DIR": filepath.Join(fx.Root, "state"),
		"HARNESS_MEMORY_PATH_PATTERN": memPat, "HARNESS_MEMORY_INDEX_NAME": "MEMORY.md"}, Home: fx.Home})
	stop := func(active bool) hookrun.Outcome {
		h, _ := registry.LookupHook(Name)
		p, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "transcript_path": tr, "stop_hook_active": active})
		return hookrun.Dispatch(context.Background(), h, bytes.NewReader(p), c)
	}
	o0 := stop(true)
	o1 := stop(false)
	o2 := stop(false)
	report(t, []ck{
		{"stop_hook_active=true → 直接放行", o0.Exit == 0 && len(o0.Stderr) == 0},
		{"memory 改了索引没跟 → exit 2 提醒", o1.Exit == 2 && strings.Contains(string(o1.Stderr), "a.md")},
		{"同一会话第二次 → 不再提醒", o2.Exit == 0 && len(o2.Stderr) == 0},
	})
}
