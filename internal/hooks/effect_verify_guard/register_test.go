package effect_verify_guard

import (
	"context"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 测试注入的示例形态。mrCreateCommandPattern 若写成两个并列 lookahead，RE2 写不出，这里用等价的 RE2 写法——
// 「同一行里既有 merge_requests（后面不紧跟 /数字）又有 -X POST / --request POST」，两种先后顺序各写一支。
const mrCreateRE2 = `merge_requests(?:[^/]|/\D|$)[^\n]*(?:-X\s+POST|--request\s+POST)|(?:-X\s+POST|--request\s+POST)[^\n]*merge_requests(?:[^/]|/\D|$)|(?:^|[;|&]\s*)glab\s+mr\s+create\b`

var testEnv = map[string]string{
	"HARNESS_DEPLOY_COMMAND_PATTERN":        `(?:^|[\n;&|(]\s*)\S*deploy-cmd\s+deploy\b`,
	"HARNESS_QUERY_COMMAND_PATTERN":         `(?:^|[\n;&|(]\s*)\S*(?:db-query|log-query)\b`,
	"HARNESS_CONFIG_CHANGE_COMMAND_PATTERN": `(?:^|[\n;&|(]\s*)\S*config-switch\b[^\n]*\b(?:set|update)\b`,
	"HARNESS_MR_CREATE_COMMAND_PATTERN":     mrCreateRE2,
	"HARNESS_MR_MERGE_COMMAND_PATTERN":      `(?:^|[;|&]\s*)glab\s+mr\s+merge\b|merge_requests/\d+/merge\b`,
}

func load(extra map[string]string) *config.Config {
	env := map[string]string{}
	for k, v := range testEnv {
		env[k] = v
	}
	for k, v := range extra {
		env[k] = v
	}
	return config.Load(config.Options{Env: env, Home: "/nonexistent-home"})
}

func whatOf(rs []rule, cmd string) string {
	if r := find(rs, cmd); r != nil {
		return r.what
	}
	return ""
}

type mapCase struct{ cmd, want string }

func checkAll(t *testing.T, label string, rs []rule, cases []mapCase) {
	t.Helper()
	for _, tc := range cases {
		if got := whatOf(rs, tc.cmd); got != tc.want {
			t.Errorf("%s：%q 期望 [%s] 实得 [%s]", label, tc.cmd, tc.want, got)
		}
	}
}

// 用例表：判据映射对不对 + 顺序有没有抢。
func TestRuleMapping(t *testing.T) {
	checkAll(t, "映射", rules(load(nil)), []mapCase{
		{"git -C /x push origin refs/heads/a:refs/heads/a", whatPush},
		{"git push", whatPush},
		{`curl -s -X POST "https://gitlab.example.com/api/v4/projects/x/merge_requests" -d t=1`, whatMRCreate},
		// @positive-control: 「PUT合并MR」必然落到「该由用户点」，落到别的规则只可能是顺序被改坏
		{`curl -s -X PUT "https://gitlab.example.com/api/v4/projects/x/merge_requests/1/merge"`, whatUserMerge},
		{"glab mr merge 1", whatUserMerge},
		{"git merge origin/main", whatGitMerge},
		{"deploy-cmd deploy test-1", whatDeploy},
		{`db-query --sql "select 1"`, whatQuery},
		{"config-switch set foo.enabled true", whatConfig},
		// 反例：查状态不是动作，不该命中任何规则
		{`curl -s "https://gitlab.example.com/api/v4/projects/x/merge_requests/1/pipelines"`, ""},
		{"git merge-base a b", ""},
		{"git log --oneline -1", ""},
		{"deploy-cmd status test-1", ""},
		// 补充边界
		{"FOO=1 git push origin x", whatPush},
		{`echo "git push"`, ""},
		{"git merge", whatGitMerge},
		{"git merge-tree a b", ""},
		{"git merge_x", ""},
		{"ls && git merge --no-ff x", whatGitMerge},
	})
}

// 自合名单：验它排在「该由用户点」前面且只命中名单内的仓。
func TestSelfMerge(t *testing.T) {
	rs := rules(load(map[string]string{"HARNESS_SELF_MERGE_PROJECTS": "team/standards,123"}))
	checkAll(t, "自合", rs, []mapCase{
		{`curl -s -X PUT "$U/api/v4/projects/team%2Fstandards/merge_requests/1/merge"`, whatSelfMerge},
		{`curl -s -X PUT "$U/api/v4/projects/123/merge_requests/1/merge"`, whatSelfMerge},
		{`curl -s -X PUT "$U/api/v4/projects/group%2Fapp/merge_requests/1/merge"`, whatUserMerge},
		{`curl -s "$U/api/v4/projects/team%2Fstandards/merge_requests/1/pipelines"`, ""},
		// 补充边界：名单项是数字时只认 projects/<id>/，不认别的数字
		{`curl -s -X PUT "$U/api/v4/projects/1234/merge_requests/123/merge"`, whatUserMerge},
		{`curl -s -X PUT "$U/api/v4/projects/team/standards/merge_requests/1/merge"`, whatSelfMerge},
		{`curl -s -X PUT "$U/api/v4/projects/team%2Fstandards2/merge_requests/1/merge"`, whatUserMerge},
	})
	// 没配合并命令形态：名单也不生效，合并命令不命中任何规则
	noMerge := config.Load(config.Options{Env: map[string]string{"HARNESS_SELF_MERGE_PROJECTS": "123"}, Home: "/x"})
	if got := whatOf(rules(noMerge), `curl -X PUT "$U/projects/123/merge_requests/1/merge"`); got != "" {
		t.Errorf("没配 mrMergeCommandPattern 时自合名单不生效，得 [%s]", got)
	}
}

func TestUnconfigured(t *testing.T) {
	c := config.Load(config.Options{Env: map[string]string{}, Home: "/x"})
	checkAll(t, "未配置", rules(c), []mapCase{
		{"deploy-cmd deploy test-1", ""},
		{"db-query --sql x", ""},
		{"glab mr merge 1", ""},
		{"git push", whatPush},
		{"git merge main", whatGitMerge},
	})
	// 配了 RE2 编译不过的正则（原 config.example.json 的 lookahead 写法）→ 按没配处理，不 panic
	bad := config.Load(config.Options{Env: map[string]string{
		"HARNESS_MR_CREATE_COMMAND_PATTERN": `(?=[^\n]*merge_requests(?!\/\d))(?=[^\n]*(?:-X\s+POST|--request\s+POST))`,
	}, Home: "/x"})
	if got := whatOf(rules(bad), `curl -X POST "$U/merge_requests"`); got != "" {
		t.Errorf("编译不过的配置应按没配处理，得 [%s]", got)
	}
}

func TestRun(t *testing.T) {
	c := load(map[string]string{"HARNESS_GIT_REMOTE": "up", "HARNESS_DEFAULT_BRANCH": "trunk"})
	p := func(ev, tool, cmd string) *hookio.Payload {
		return &hookio.Payload{HookEventName: ev, ToolName: tool, ToolInput: map[string]any{"command": cmd}}
	}
	r := run(context.Background(), p("PostToolUse", "Bash", "glab mr merge 1"), c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "git show up/trunk:<file>") || !strings.Contains(r.Message, "§2b") {
		t.Fatalf("合并 MR 应提醒且远端 / 主干名来自配置，得 %+v", r)
	}
	for _, pp := range []*hookio.Payload{p("PreToolUse", "Bash", "git push"), p("PostToolUse", "Edit", "git push"), p("PostToolUse", "Bash", ""), p("PostToolUse", "Bash", "ls")} {
		if r := run(context.Background(), pp, c); !r.IsPass() {
			t.Errorf("%+v 应放行，得 %+v", pp, r)
		}
	}
}
