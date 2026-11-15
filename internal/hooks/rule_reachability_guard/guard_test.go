package rule_reachability_guard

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

func D(file string, lines ...string) string {
	b := make([]string, 0, len(lines))
	for _, l := range lines {
		b = append(b, "+"+l)
	}
	return "diff --git a/" + file + " b/" + file + "\n--- a/" + file + "\n+++ b/" + file + "\n" + strings.Join(b, "\n") + "\n"
}

// 用例表。
func TestVerdict(t *testing.T) {
	cases := []struct {
		name string
		diff string
		want bool
	}{
		// @positive-control: 往普通规则文件加判据、没答可达性，必然命中。不命中就只可能是本门整个没接上。
		{"往 conventions.md 加判据、没答可达性", D("services/foo/conventions.md",
			"### 🔴 HTTP 客户端的解码目标必须是业务结构体，禁止再套一层信封",
			"判据（写完新 client 立刻自查）：解码目标类型里有 Success 字段 → 一定错"), true},
		{"同一段里答了可达性 → 放行", D("services/foo/conventions.md",
			"禁止再套信封。", "已挂进 hooks/<对应的钩子>.js，commit 时机械触发"), false},
		{"往 always-on 加判据，只有规则没有载体", D("rules/always-on.md",
			"**9x 先列再改。** 改配置前先列出受影响的条目。", "🔴 未列出受影响条目之前，必须不动配置文件。"), true},
		{"always-on + 只写「每轮注入」→ 仍然命中（循环自证，用被改文件自身的性质作证）", D("rules/always-on.md",
			"必须先答可达性。", "本条每轮注入，所以看得见。"), true},
		{"always-on + 指名机械载体 → 放行", D("rules/always-on.md",
			"必须先答可达性。", "机械门：hooks/rule-reachability-guard.js，git commit 时触发"), false},
		{"always-on + 指名载体（harness check <名>）→ 放行", D("rules/always-on.md",
			"必须先答可达性。", "机械门：harness check link-check ，每次 pipeline 跑"), false},
		{"internal/checks/ 下的 md → 放行", D("internal/checks/foo/README.md", "必须挂进 CI"), false},
		{"always-on + 显式声明做不成门 + 理由 → 放行", D("rules/always-on.md",
			"必须先答可达性。", "⭕ 这条做不成门：判「答的是不是那个问题」要读语义，确定性 ❌"), false},
		{"改的是 SKILL.md → 放行", D("skills/foo/SKILL.md", "一律先读 X"), false},
		{"改的是 ci/ 下的门 → 放行", D("ci/reachability-check.sh", "必须挂进 job"), false},
		{"只是叙述、无无条件措辞 → 放行", D("docs/writing/writing.md", "这一节讲的是排版习惯，读起来更顺。"), false},
		{"非 .md（代码）→ 放行", D("tools/foo.js", "// 必须先校验"), false},
		{"多文件：一个该拦一个放行 → 只报该拦的那个", D("docs/process/foo.md", "一律先跑 X") + D("skills/foo/SKILL.md", "必须 Y"), true},
		// 补：边界
		{"hooks/ 下的 md → 放行", D("hooks/README.md", "必须登记"), false},
		{"always-on + 「确定性：❌」声明 → 放行", D("rules/always-on.md", "必须先答。", "确定性：❌"), false},
		{"空 diff → 放行", "", false},
	}
	for _, tc := range cases {
		if got := len(Verdict(tc.diff)) > 0; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
	multi := Verdict(D("docs/process/foo.md", "一律先跑 X") + D("skills/foo/SKILL.md", "必须 Y"))
	if len(multi) != 1 || !strings.HasSuffix(multi[0].File, "foo.md") || multi[0].Line != "一律先跑 X" {
		t.Errorf("多文件命中范围只含该拦的那个：%+v", multi)
	}
}

func TestRepoDirFromCmd(t *testing.T) {
	home := "/home/u"
	cases := []struct{ name, cmd, want string }{
		{"git -C 优先", "git -C /tmp/r commit -m x", "/tmp/r"},
		{"开头的 cd", "cd /tmp/r && git add -A && git commit -m x", "/tmp/r"},
		{"带引号的 cd", `cd "/a b/c" && git commit -m x`, "/a b/c"},
		// @positive-control: 钩子拿的是 shell 展开前的原文，`~` 是字面字符；不展开就 `git -C '~/...'` 失败 → 门静默放行。
		{"带 ~ 的 cd", "cd ~/src/rules-repo && git commit -m x", home + "/src/rules-repo"},
		{"带 ~ 的 git -C", "git -C ~/src/tools-repo commit -m x", home + "/src/tools-repo"},
		{"都没有 → 回落 ev.cwd", "git commit -m x", "/fallback"},
		{"cd 不在段首（echo cd）→ 不认", "echo cd /x; git commit", "/fallback"},
	}
	for _, tc := range cases {
		if got := RepoDirFromCmd(home, tc.cmd, "/fallback"); got != tc.want {
			t.Errorf("仓定位·%s：期望 %s 实得 %s", tc.name, tc.want, got)
		}
	}
	if got := RepoDirFromCmd(home, "git commit", ""); got != "." {
		t.Errorf("无 cwd → .，实得 %s", got)
	}
}

// RE2 改写对照：IsCommitCmd 等价于 commit(?![-\w])。
func TestIsCommitCmd(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git commit -m x": true, "A=1 git commit": true, "git commit-tree x": false, "git commits": false,
		"echo git commit": false, "(git -C /r commit)": true,
	} {
		if got := IsCommitCmd(cmd); got != want {
			t.Errorf("IsCommitCmd(%q)：期望 %v 实得 %v", cmd, want, got)
		}
	}
}

func dispatch(c *config.Config, cwd string) hookrun.Outcome {
	h, _ := registry.LookupHook(Name)
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "session_id": "s1",
		"cwd": cwd, "tool_input": map[string]any{"command": "git commit -m x"}})
	return hookrun.Dispatch(context.Background(), h, bytes.NewReader(b), c)
}

// 端到端：规则仓里暂存一条没答可达性的判据 → deny 一次；重跑放行；非规则仓不管。
func TestEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	if err := os.WriteFile(filepath.Join(fx.Repo, "rule.md"), []byte("一律先跑 X\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.Git(t, "add", "rule.md")
	log := &testkit.NetLog{}
	mk := func(rules string) *config.Config {
		return config.Load(config.Options{Env: map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf,
			"HARNESS_HOOKS_ENABLE": Name, "HARNESS_STATE_DIR": filepath.Join(fx.Root, "state-"+rules), "HARNESS_CMD_GIT": "git",
			"HARNESS_RULE_REPO_NAMES": rules}, Home: fx.Home,
			Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: log, Who: Name, Env: fx.GitEnv}})
	}
	c := mk("b") // origin = https://github.com/a/b.git → 仓名 b
	o1, o2 := dispatch(c, fx.Repo), dispatch(c, fx.Repo)
	o3 := dispatch(mk("other"), fx.Repo)
	checks := []struct {
		name string
		ok   bool
	}{
		{"规则仓 + 没答可达性 → deny", strings.Contains(string(o1.Stdout), "rule.md") && strings.Contains(string(o1.Stdout), "deny")},
		{"原样重跑 → 放行", len(o2.Stdout) == 0},
		{"非规则仓 → 放行", len(o3.Stdout) == 0},
		{"零外发", len(log.Entries()) == 0},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%s", ck.name, o1.Stdout)
		}
	}
}
