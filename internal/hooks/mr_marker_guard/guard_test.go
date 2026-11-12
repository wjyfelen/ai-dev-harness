package mr_marker_guard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// createPattern 读仓里 config.example.json 实际发布的 mrCreateCommandPattern（RE2 写法），
// 测的就是用户照抄示例时拿到的那一条。
func createPattern(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "config.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	s, _ := m["mrCreateCommandPattern"].(string)
	return s
}

func createRe(t *testing.T) *regexp.Regexp {
	t.Helper()
	return regexp.MustCompile(createPattern(t))
}

var files = map[string]string{
	"/tmp/ok.md":  "改了啥\n\nReview-Found: 3\n",
	"/tmp/bad.md": "改了啥\n",
	"/tmp/esc.md": "修线上\n\nReview-Found: 0\nEscaped: 1\n",
}

func rf(p string) (string, error) {
	if s, ok := files[p]; ok {
		return s, nil
	}
	return "", errors.New("no such file")
}

const sha = "aaaaaaaaaaaa1111"

func okPipe(string, string, string) Pipeline {
	return Pipeline{Status: "success", PipelineSha: sha, HeadSha: sha, ID: 1}
}

func missing(h *Hit) string {
	if h == nil {
		return ""
	}
	return h.Missing
}

// 前三条判据的用例；流水线统一注入「绿且 sha 对得上」。
func TestVerdictMarkers(t *testing.T) {
	re := createRe(t)
	cases := []struct{ name, cmd, want string }{
		{"带 Review-Found 的正常 MR → 放行",
			`curl -s -X POST -H "PRIVATE-TOKEN: x" --data-urlencode "description@/tmp/ok.md" https://git/api/v4/projects/p/merge_requests`, ""},
		{"没带标记 → 拦",
			`curl -s -X POST -H "PRIVATE-TOKEN: x" --data-urlencode "description@/tmp/bad.md" https://git/api/v4/projects/p/merge_requests`, "Review-Found"},
		{"内联描述没带标记 → 拦",
			`curl -X POST --data-urlencode "description=顺手改了点东西" https://git/api/v4/projects/p/merge_requests`, "Review-Found"},
		{"内联描述带标记 → 放行",
			`curl -X POST --data-urlencode "description=改了啥 Review-Found: 2" https://git/api/v4/projects/p/merge_requests`, ""},
		{"查 MR 状态（GET 单个）→ 放行",
			`curl -s -H "PRIVATE-TOKEN: x" https://git/api/v4/projects/p/merge_requests/1`, ""},
		{"列 MR（GET 集合）→ 放行",
			`curl -s -H "PRIVATE-TOKEN: x" "https://git/api/v4/projects/p/merge_requests?state=opened"`, ""},
		{"POST 评论到某个 MR → 放行（不是新建 MR）",
			`curl -X POST --data-urlencode "body=断言过了" https://git/api/v4/projects/p/merge_requests/1/notes`, ""},
		{"描述从别处来、命令里读不到 → 放行（形状认不出不拦）",
			`curl -X POST --data-urlencode "title=x" https://git/api/v4/projects/p/merge_requests`, ""},
		{"文件读不到 → 放行",
			`curl -X POST --data-urlencode "description@/tmp/missing.md" https://git/api/v4/projects/p/merge_requests`, ""},
		{"hotfix 且只有 Review-Found → 拦，要 Escaped",
			`curl -X POST --data-urlencode "source_branch=hotfix/order-500" --data-urlencode "description@/tmp/ok.md" https://git/api/v4/projects/p/merge_requests`, "Escaped"},
		{"hotfix 且两个标记都有 → 放行",
			`curl -X POST --data-urlencode "source_branch=hotfix/order-500" --data-urlencode "description@/tmp/esc.md" https://git/api/v4/projects/p/merge_requests`, ""},
		{"glab mr create 没带标记 → 拦", `glab mr create --title x --description "改了点东西"`, "Review-Found"},
		{"echo 里提到 merge_requests → 放行（提及不是执行）", `echo "去 merge_requests 页面看看" `, ""},
		// 补充边界
		{"review-found 大小写不敏感 → 放行",
			`curl -X POST --data-urlencode "description=x review-found: 0" https://git/api/v4/projects/p/merge_requests`, ""},
		{"--field 未加引号写法没带标记 → 拦",
			`curl -X POST --form description=x https://git/api/v4/projects/p/merge_requests`, "Review-Found"},
		{"线上故障信号在标题里 → 要 Escaped",
			`curl -X POST --data-urlencode "title=修线上故障" --data-urlencode "description@/tmp/ok.md" https://git/api/v4/projects/p/merge_requests`, "Escaped"},
	}
	for _, tc := range cases {
		if got := missing(Verdict(re, tc.cmd, rf, okPipe)); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
}

const mrCmd = `curl -X POST --data-urlencode "source_branch=feat/x" ` +
	`--data-urlencode "description=改了啥 Review-Found: 1" ` +
	`https://gitlab.example.com/api/v4/projects/team%2Fautomation/merge_requests`

func TestVerdictPipeline(t *testing.T) {
	re := createRe(t)
	pipe := func(p Pipeline) PipelineFunc { return func(string, string, string) Pipeline { return p } }
	cases := []struct {
		name string
		pipe PipelineFunc
		want string
	}{
		// @positive-control: 「红流水线必须被拦」必然命中；不命中只可能是判据 4 整个没接上。
		{"红流水线必须被拦", pipe(Pipeline{Status: "failed", PipelineSha: sha, HeadSha: sha, ID: 9}), "PipelineGreen"},
		{"running 也要拦（等它跑完）", pipe(Pipeline{Status: "running", PipelineSha: sha, HeadSha: sha, ID: 9}), "PipelineGreen"},
		{"还没有流水线 → 拦", pipe(Pipeline{Status: "none", HeadSha: sha}), "PipelineGreen"},
		{"绿的是旧 sha → 拦", pipe(Pipeline{Status: "success", PipelineSha: "bbbbbbbb2222", HeadSha: sha, ID: 9}), "PipelineGreen"},
		{"远端没这个分支 → 拦（动作是 push）", pipe(Pipeline{Status: "no-branch"}), "PipelineGreen"},
		{"拿不到状态 → 拦，不是放行", pipe(Pipeline{Err: "timeout"}), "PipelineGreen"},
		{"绿且 sha 对得上 → 放行", okPipe, ""},
		{"跳过判据 4 → 放行", pipe(Pipeline{Skip: true}), ""},
	}
	for _, tc := range cases {
		if got := missing(Verdict(re, mrCmd, rf, tc.pipe)); got != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
	// 抽不出分支/项目 = 形状认不出 → 放行
	noBranch := `curl -X POST --data-urlencode "description=x Review-Found: 0" https://gitlab.example.com/api/v4/projects/p/merge_requests`
	if h := Verdict(re, noBranch, rf, pipe(Pipeline{Err: "should not be called"})); h != nil {
		t.Errorf("抽不出分支应放行，实得 %s", h.Missing)
	}
	// source_branch 解码失败 = 形状认不出 → 放行（fail-open）
	badEnc := strings.Replace(mrCmd, "feat/x", "feat%zz", 1)
	if h := Verdict(re, badEnc, rf, pipe(Pipeline{Err: "x"})); h != nil {
		t.Errorf("source_branch 解码失败应放行，实得 %s", h.Missing)
	}
}

// fakeGL 按路径回包，并记下请求 URL。
type fakeGL struct {
	calls []string
	resp  map[string]string // URL 子串 → JSON 回包
	code  map[string]int
}

func (f *fakeGL) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL.String()
	f.calls = append(f.calls, u)
	for k, body := range f.resp {
		if strings.Contains(u, k) {
			code := 200
			if c, ok := f.code[k]; ok {
				code = c
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
		}
	}
	return nil, errors.New("no route")
}

func glClient(rt http.RoundTripper, url string) *gitlab.Client {
	return gitlab.NewWith(config.GitLab{URL: url, Token: "x"}, rt, gitlab.Options{})
}

// 判据 4 的网络侧：MR 地址在 github.com / 没接入 GitLab → 跳过，零请求。
func TestFetchPipelineSkip(t *testing.T) {
	f := &fakeGL{}
	r1 := FetchPipeline(context.Background(), glClient(f, "https://gitlab.example.com"), "a%2Fb", "feat/x",
		"curl -X POST https://github.com/api/v4/projects/a%2Fb/merge_requests")
	r2 := FetchPipeline(context.Background(), glClient(f, ""), "a%2Fb", "feat/x", mrCmd)
	if !r1.Skip || !r2.Skip || len(f.calls) != 0 {
		t.Errorf("非 gitlab.url 主机 / 未接入时应跳过且零请求：%+v %+v %v", r1, r2, f.calls)
	}
}

func TestFetchPipelineStates(t *testing.T) {
	br := `{"commit":{"id":"` + sha + `"}}`
	cases := []struct {
		name string
		f    *fakeGL
		ok   func(Pipeline) bool
	}{
		{"绿且同 sha", &fakeGL{resp: map[string]string{"/pipelines": `[{"status":"success","sha":"` + sha + `","id":7}]`, "/branches/": br}},
			func(p Pipeline) bool { return p.Status == "success" && p.HeadSha == sha && p.ID == 7 }},
		{"分支 404 → no-branch", &fakeGL{resp: map[string]string{"/pipelines": `[]`, "/branches/": `{}`}, code: map[string]int{"/branches/": 404}},
			func(p Pipeline) bool { return p.Status == "no-branch" }},
		{"没流水线 → none", &fakeGL{resp: map[string]string{"/pipelines": `[]`, "/branches/": br}},
			func(p Pipeline) bool { return p.Status == "none" && p.HeadSha == sha }},
		{"分支回包没 commit → error", &fakeGL{resp: map[string]string{"/pipelines": `[]`, "/branches/": `{}`}},
			func(p Pipeline) bool { return strings.Contains(p.Err, "没有 commit") }},
		{"流水线 500 → error", &fakeGL{resp: map[string]string{"/pipelines": `{}`, "/branches/": br}, code: map[string]int{"/pipelines": 500}},
			func(p Pipeline) bool { return strings.Contains(p.Err, "查不到流水线") }},
		{"连不上 / 超时（无 HTTP 回包）→ 判据 4 跳过，不因外部故障拦", &fakeGL{},
			func(p Pipeline) bool { return p.Skip && p.Err == "" }},
	}
	for _, tc := range cases {
		got := FetchPipeline(context.Background(), glClient(tc.f, "https://gitlab.example.com"), "team%2Fautomation", "feat/x", mrCmd)
		if !tc.ok(got) {
			t.Errorf("%s：实得 %+v", tc.name, got)
		}
	}
	f := &fakeGL{resp: map[string]string{"/pipelines": `[]`, "/branches/": br}}
	FetchPipeline(context.Background(), glClient(f, "https://gitlab.example.com"), "team%2Fautomation", "feat/x", mrCmd)
	want := []string{"/projects/team%2Fautomation/pipelines?ref=feat%2Fx&per_page=1", "/projects/team%2Fautomation/repository/branches/feat%2Fx"}
	for i, w := range want {
		if i >= len(f.calls) || !strings.HasSuffix(f.calls[i], w) {
			t.Errorf("第 %d 个请求应以 %s 结尾：%v", i, w, f.calls)
		}
	}
}

// config.example.json 里 mrCreateCommandPattern 的 RE2 写法在固化样例上的期望判定。
// want 是该形态应有的结果（含「merge_requests 后紧跟 /数字 不算新建」等断言语义的等价改写）。
var compatSamples = []struct {
	cmd  string
	want bool
}{
	{`curl -s -X POST -H "PRIVATE-TOKEN: x" --data-urlencode "description@/tmp/ok.md" https://git/api/v4/projects/p/merge_requests`, true},
	{`curl -s -H "PRIVATE-TOKEN: x" https://git/api/v4/projects/p/merge_requests/1`, false},
	{`curl -s -H "PRIVATE-TOKEN: x" "https://git/api/v4/projects/p/merge_requests?state=opened"`, false},
	{`curl -X POST --data-urlencode "body=x" https://git/api/v4/projects/p/merge_requests/1/notes`, false},
	{`curl --request POST https://git/api/v4/projects/p/merge_requests`, true},
	{`curl https://git/api/v4/projects/p/merge_requests -X POST`, true},
	{`curl https://git/api/v4/projects/p/merge_requests/ -X POST`, true},
	{`curl https://git/api/v4/projects/p/merge_requests/abc -X POST`, true},
	{"curl -X POST x\ncurl https://git/api/v4/projects/p/merge_requests", false},
	{"curl -X\nPOST https://git/api/v4/projects/p/merge_requests", false},
	{`curl -X POST https://git/api/v4/projects/p/merge_requests`, true},
	{`curl -X POST https://git/api/v4/projects/p/merge_requests/1/merge && curl -X POST .../merge_requests`, true},
	{`glab mr create --title x`, true},
	{`ls && glab mr create -t x`, true},
	{`echo glab mr create`, false},
	{`echo "去 merge_requests 页面看看" `, false},
	{`git push -o merge_request.create origin x`, false},
	{`curl -X POST https://g/merge_requests/12 https://g/merge_requests`, true},
	{`curl https://g/merge_requests-X POST`, true},
	{`curl https://g/merge_requests/-X POST`, true},
	{`curl https://g/merge_requests/1-X POST`, false},
	{`curl https://g/merge_requests--request POST`, true},
	{"curl https://g/merge_requests/\n-X POST", false},
	{`-X POST merge_requests/`, true},
	{`-X POST merge_requests/5 merge_requests/x`, true},
	{`glab  mr  create`, true},
	{`a;glab mr create`, true},
	{`x|glab mr create`, true},
	{`x &glab mr create`, true},
	{`x(glab mr create`, false},
}

func TestCreatePatternCompat(t *testing.T) {
	re := createRe(t)
	for _, s := range compatSamples {
		// @positive-control: 样例里 `curl -X POST …/merge_requests` 必然命中；不命中就是样例配置的正则坏了
		if got := re.MatchString(s.cmd); got != s.want {
			t.Errorf("判定与期望不一致：%q 期望=%v 实得=%v", s.cmd, s.want, got)
		}
	}
}

// 端到端：经 run() 走配置 + 假 Transport，会话仓 origin 在 gitlab.url 主机上；红流水线 → deny，文案带出处。
func TestRunEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	fx.Git(t, "remote", "set-url", "origin", "https://gitlab.example.com/team/automation.git")
	f := &fakeGL{resp: map[string]string{"/pipelines": `[{"status":"failed","sha":"` + sha + `","id":3}]`,
		"/branches/": `{"commit":{"id":"` + sha + `"}}`}}
	env := map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.GitLabConf, "HARNESS_CMD_GIT": "git",
		"GITLAB_TOKEN": "x", "HARNESS_MR_CREATE_COMMAND_PATTERN": createPattern(t)}
	load := func() *config.Config {
		return config.Load(config.Options{Env: env, Home: fx.Home, Transport: f,
			Runner: &testkit.TrapRunner{Inner: sysexec.OS{}, Log: &testkit.NetLog{}, Who: Name, Env: fx.GitEnv}})
	}
	p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Bash", Cwd: fx.Repo, ToolInput: map[string]any{"command": mrCmd}}
	r := run(context.Background(), p, load())
	checks := []struct {
		name string
		ok   bool
	}{
		{"红流水线 → deny", r.Kind == hookio.KindDeny},
		{"文案说明流水线", strings.Contains(r.Message, "提 MR 前流水线必须是绿的")},
		{"文案带出处", strings.Contains(r.Message, "判据出处：docs/process/dev-flow.md §② 关")},
		{"发了两个请求", len(f.calls) == 2},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%+v calls=%v", ck.name, r, f.calls)
		}
	}
	// origin 不在 gitlab.url 主机 → 判据 4 跳过、零请求（见 originOnGitLab）
	f.calls = nil
	fx.Git(t, "remote", "set-url", "origin", "https://github.com/a/b.git")
	if r := run(context.Background(), p, load()); !r.IsPass() || len(f.calls) != 0 {
		t.Errorf("origin=github.com 应跳过判据 4 且零请求：%+v %v", r, f.calls)
	}
	// 判据 1~3 不依赖 origin：缺 Review-Found 照样拦
	p2 := &hookio.Payload{HookEventName: "PreToolUse", Cwd: fx.Repo, ToolInput: map[string]any{
		"command": strings.Replace(mrCmd, "Review-Found: 1", "x", 1)}}
	if r := run(context.Background(), p2, load()); r.Kind != hookio.KindDeny || !strings.Contains(r.Message, "Review-Found: N") {
		t.Errorf("缺 Review-Found 应 deny：%+v", r)
	}
	delete(env, "HARNESS_MR_CREATE_COMMAND_PATTERN")
	if r := run(context.Background(), p2, load()); !r.IsPass() {
		t.Errorf("没配 mrCreateCommandPattern 应放行：%+v", r)
	}
	env["HARNESS_MR_CREATE_COMMAND_PATTERN"] = `(?=x)merge_requests`
	if r := run(context.Background(), p2, load()); !r.IsPass() {
		t.Errorf("配了 RE2 不支持的断言写法（编译失败）应按没配放行：%+v", r)
	}
}

func TestReasonTexts(t *testing.T) {
	for _, m := range []string{"Review-Found", "Escaped", "PipelineGreen"} {
		r := Reason(&Hit{Missing: m, Detail: "D"})
		if !strings.HasSuffix(r, "（判据出处：docs/process/dev-flow.md §② 关）") {
			t.Errorf("%s 文案缺出处：%s", m, r)
		}
	}
}
