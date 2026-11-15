// Package mr_marker_guard：提 MR 时必须带上 `Review-Found:`，线上缺陷的修复还要带 `Escaped:`。
//
// 事件：PreToolUse，matcher Bash。命中就 **deny**（不是提醒）。
//
// 为什么要拦而不是提醒：这两个标记是「② 关有没有用」和「逃逸率」的唯一数据源，
// 填写时机是提 MR 那一瞬间，过了就补不上（补记的数不可信）。
//
// 判据（三条一起满足才拦，任一不满足就放行）：
//  1. 这条命令确实在**新建 MR**（形态由配置 mrCreateCommandPattern 给出；没配则本钩子不生效）
//  2. 能**确定地读到描述正文**：内联的 `description=...`，或 `description@<文件>`（读那个文件）。
//     读不到就放行：形状认不出来时拦，会拦到本来写对了的命令。
//  3. 描述里没有 `Review-Found:`（或：像线上缺陷修复却没有 `Escaped:`）
//
// 「像线上缺陷修复」的信号：分支名/标题里出现 hotfix、线上、故障、P0、回滚。宁可窄。
//
// 判据 4：提 MR 前，该分支最近一条 pipeline 必须是 success，且它的 sha 必须等于分支 HEAD。
// sha 必须对得上：旧 sha 的绿流水线证明的是旧代码。只在配了 gitlab.url + GITLAB_TOKEN、
// 且命令里的 API 地址与会话所在仓的 origin 都在 gitlab.url 主机上时生效；否则跳过判据 4（不发请求、不拦）。
// （同时核会话仓的 origin，见 originOnGitLab。）
//
// fail-open 的边界：形状认不出来 → 放行；没接入 GitLab / 目标主机不是 gitlab.url 主机 → 跳过判据 4；
// 接入了、形状认出来了但拿不到流水线状态 → 拦：「门没跑成」不等于「门过了」。
//
// 🔴 RE2 不支持断言：`(?=…merge_requests(?!\/\d))(?=…POST)` 这类写法编译失败（= 没配）。
// config.example.json 给出了无断言的等价写法，样例判定见 guard_test.go。
package mr_marker_guard

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "mr-marker-guard"

const apiTimeout = 15 * time.Second

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		UsesGitLab: true,
		Probe:      &registry.NetProbe{Payloads: []string{"pre-bash-mr-create-gitlab"}},
		Run:        run,
	})
}

var (
	// 线上缺陷修复的信号（窄口径）
	prodFixRe     = regexp.MustCompile(`(?i)hotfix|线上(缺陷|问题|故障|bug)|故障|P0|回滚`)
	reviewFoundRe = regexp.MustCompile(`(?i)Review-Found:\s*\d+`)
	escapedRe     = regexp.MustCompile(`(?i)Escaped:\s*\d+`)
	atFileRe      = regexp.MustCompile(`description@([^"'\s]+)`)
	quotedDescRe  = regexp.MustCompile(`["']description=([^"']*)["']`)
	inlineDescRe  = regexp.MustCompile(`description=((?:"[^"]*")|(?:'[^']*')|(?:[^"'\s][^\s]*))`)
	glabDescRe    = regexp.MustCompile(`--description\s+((?:"[^"]*")|(?:'[^']*'))`)
	quoteEndsRe   = regexp.MustCompile(`^["']|["']$`)
	srcBranchRe   = regexp.MustCompile(`["']?source_branch=([^"'\s&]+)`)
	glabBranchRe  = regexp.MustCompile(`--source-branch\s+(?:["']([^"']+)["']|(\S+))`)
	projectRe     = regexp.MustCompile(`/api/v4/projects/([^/\s"']+)/merge_requests`)
	apiRootRe     = regexp.MustCompile(`(https?://[^\s"'/]+)/api/v4/`)
)

// ExtractDescription 从命令里把描述正文取出来；取不到 ok=false（调用方一律放行）。
func ExtractDescription(cmd string, readFile func(string) (string, error)) (string, bool) {
	// --data-urlencode "description@/path/to/file"
	if m := atFileRe.FindStringSubmatch(cmd); m != nil {
		s, err := readFile(m[1])
		return s, err == nil
	}
	// --data-urlencode "description=正文…"：引号在 description **前面**，正文一直到闭引号。
	// 先试这一种：下面那条会在第一个空格处截断，把「description=改了啥 Review-Found: 2」读成「改了啥」。
	if m := quotedDescRe.FindStringSubmatch(cmd); m != nil {
		return m[1], true
	}
	// --field description=… / 未加引号的写法
	if m := inlineDescRe.FindStringSubmatch(cmd); m != nil {
		return quoteEndsRe.ReplaceAllString(m[1], ""), true
	}
	if m := glabDescRe.FindStringSubmatch(cmd); m != nil {
		return quoteEndsRe.ReplaceAllString(m[1], ""), true
	}
	return "", false
}

// ExtractBranch 从命令里抽 source_branch；抽不到（或 URL 解码失败）ok=false。
func ExtractBranch(cmd string) (string, bool) {
	if m := srcBranchRe.FindStringSubmatch(cmd); m != nil {
		// 解码失败 → 整个钩子 fail-open
		b, err := url.PathUnescape(m[1])
		return b, err == nil
	}
	if m := glabBranchRe.FindStringSubmatch(cmd); m != nil {
		if m[1] != "" {
			return m[1], true
		}
		return m[2], true
	}
	return "", false
}

// ExtractProject 从命令里抽项目（URL 编码后的 path）。
func ExtractProject(cmd string) string {
	if m := projectRe.FindStringSubmatch(cmd); m != nil {
		return m[1]
	}
	return ""
}

// ExtractAPIRoot 是命令里 API 调用的根（/api/v4/ 之前那段）。
func ExtractAPIRoot(cmd string) string {
	if m := apiRootRe.FindStringSubmatch(cmd); m != nil {
		return m[1]
	}
	return ""
}

// Pipeline 是判据 4 拿到的状态。Skip = 判据 4 不生效；Err 非空 = 拿不到。
type Pipeline struct {
	Skip        bool
	Err         string
	Status      string
	PipelineSha string
	HeadSha     string
	ID          int64
}

// PipelineFunc 查该分支最近一条 pipeline 与分支 HEAD（测试注入）。
type PipelineFunc func(project, branch, cmd string) Pipeline

// FetchPipeline 经 internal/gitlab 查判据 4 所需的状态。
func FetchPipeline(ctx context.Context, cl *gitlab.Client, project, branch, cmd string) Pipeline {
	if !cl.Configured() {
		return Pipeline{Skip: true} // 没接入 GitLab：判据 4 不生效
	}
	if root := ExtractAPIRoot(cmd); root != "" && !cl.Allowed(root+"/api/v4/") {
		return Pipeline{Skip: true} // 目标不在 gitlab.url 主机上
	}
	pl := get(ctx, cl, "/projects/"+project+"/pipelines?ref="+url.QueryEscape(branch)+"&per_page=1")
	br := get(ctx, cl, "/projects/"+project+"/repository/branches/"+url.PathEscape(branch))
	if br.Status == 0 || pl.Status == 0 {
		// 连不上 / 超时（没有任何 HTTP 回包）：GitLab 本身不可用，不是「流水线不绿」——判据 4 跳过，不因外部故障拦提 MR
		return Pipeline{Skip: true}
	}
	if br.Status == 404 {
		return Pipeline{Status: "no-branch"}
	}
	if !br.OK {
		return Pipeline{Err: "查不到分支 " + branch + " 的 HEAD（" + br.Err + "）"}
	}
	if !pl.OK {
		return Pipeline{Err: "查不到流水线（" + pl.Err + "）"}
	}
	return decodePipeline(br.Data, pl.Data, branch)
}

// decodePipeline 从分支回包与流水线列表回包里取判据 4 要的字段。
func decodePipeline(brData, plData json.RawMessage, branch string) Pipeline {
	var b struct {
		Commit *struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	_ = json.Unmarshal(brData, &b)
	if b.Commit == nil || b.Commit.ID == "" {
		return Pipeline{Err: "查不到分支 " + branch + " 的 HEAD（响应里没有 commit）"}
	}
	var pls []struct {
		Status string `json:"status"`
		Sha    string `json:"sha"`
		ID     int64  `json:"id"`
	}
	if json.Unmarshal(plData, &pls) != nil || len(pls) == 0 {
		return Pipeline{Status: "none", HeadSha: b.Commit.ID}
	}
	return Pipeline{Status: pls[0].Status, PipelineSha: pls[0].Sha, HeadSha: b.Commit.ID, ID: pls[0].ID}
}

func get(ctx context.Context, cl *gitlab.Client, p string) gitlab.Response {
	ctx2, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	return cl.GetJSON(ctx2, p)
}

// Hit 是命中结果；Missing ∈ Review-Found / Escaped / PipelineGreen。
type Hit struct {
	Missing string
	Detail  string
}

// Verdict 是判定：nil = 放行。
func Verdict(createRe *regexp.Regexp, cmd string, readFile func(string) (string, error), getPipeline PipelineFunc) *Hit {
	if !createRe.MatchString(cmd) {
		return nil
	}
	desc, ok := ExtractDescription(cmd, readFile)
	if !ok {
		return nil // 形状认不出来 → 放行（见头部判据 2）
	}
	if !reviewFoundRe.MatchString(desc) {
		return &Hit{Missing: "Review-Found"}
	}
	// 线上缺陷修复：信号在整条命令里找（标题、分支名都在命令里）
	if prodFixRe.MatchString(cmd) && !escapedRe.MatchString(desc) {
		return &Hit{Missing: "Escaped"}
	}
	// ── 判据 4：流水线必须是绿的，且绿的是当前 sha ──
	branch, ok := ExtractBranch(cmd)
	project := ExtractProject(cmd)
	if !ok || branch == "" || project == "" {
		return nil // 形状认不出来 → 放行
	}
	return pipelineHit(getPipeline(project, branch, cmd), project, branch)
}

func pipelineHit(p Pipeline, project, branch string) *Hit {
	if p.Skip {
		return nil
	}
	if d := unknownDetail(p, project, branch); d != "" {
		return &Hit{Missing: "PipelineGreen", Detail: d}
	}
	if d := statusDetail(p, branch); d != "" {
		return &Hit{Missing: "PipelineGreen", Detail: d}
	}
	return nil
}

// unknownDetail：拿不到状态 / 远端没分支 / 还没有流水线。
func unknownDetail(p Pipeline, project, branch string) string {
	switch {
	case p.Err != "":
		return "拿不到 " + branch + " 的流水线状态（" + p.Err + "）。**「门没跑成」不等于「门过了」**——" +
			"自己查一次再提：代码托管 API " +
			"`/projects/" + project + "/pipelines?ref=" + branch + "&per_page=1`（凭证从环境变量取、经 stdin 或配置文件传给请求工具，不写进命令行）"
	case p.Status == "no-branch":
		return "远端没有分支 " + branch + " —— 先 `git push`，等流水线跑完绿了再提 MR。"
	case p.Status == "none":
		return branch + " 推上去了但还没有任何流水线。等它起来跑完，绿了再提 MR。"
	}
	return ""
}

// statusDetail：绿的是旧 sha / 不是 success。
func statusDetail(p Pipeline, branch string) string {
	id := strconv.FormatInt(p.ID, 10)
	if p.PipelineSha != "" && p.HeadSha != "" && p.PipelineSha != p.HeadSha {
		return branch + " 最近一条流水线 #" + id + " 是 " + p.Status + "，但它的 sha 是 " +
			short(p.PipelineSha) + "，而分支 HEAD 是 " + short(p.HeadSha) + " —— " +
			"**它证明的是旧代码**。等当前 sha 的流水线跑完。"
	}
	if p.Status == "success" {
		return ""
	}
	tail := "\n  🔴 先修好再提 —— 不要把红的 MR 交给用户。"
	if p.Status == "running" || p.Status == "pending" || p.Status == "created" {
		tail = "\n  等它跑完再提。"
	}
	return branch + " 最近一条流水线 #" + id + " 是 **" + p.Status + "**（sha " + short(p.PipelineSha) + "）。" + tail
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// originOnGitLab：会话所在仓的 origin 主机也必须是 gitlab.url 主机（internal/gitlab 判据 2），否则跳过判据 4。
// 只核命令里的 API 地址不够：origin 在别的托管上时照样会带 token 去查，违反 internal/gitlab 判据 2，
// 也过不了 default-off 的 B 段（origin=github.com 必须零外发）。
// 没配 git / 不在 git 仓里 / 取不到 origin → 判据 4 不生效（fail-open，与「没接入」同口径）。
func originOnGitLab(ctx context.Context, c *config.Config, cl *gitlab.Client, cwd string) bool {
	if !cl.Configured() {
		return true // 交给 FetchPipeline 判「没接入」
	}
	if cwd == "" {
		cwd = "."
	}
	remote, err := gitx.Run(ctx, c, cwd, "remote", "get-url", c.GitRemote())
	if err != nil {
		return false
	}
	_, ok := cl.ForRemote(remote)
	return ok
}

func readFile(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	createRe, ok := c.NeedRegex("mrCreateCommandPattern", "HARNESS_MR_CREATE_COMMAND_PATTERN", "")
	if !ok {
		return hookio.Pass()
	}
	cl := gitlab.New(c, gitlab.Options{Tag: Name})
	fetch := func(project, branch, cmd string) Pipeline {
		if !originOnGitLab(ctx, c, cl, p.Cwd) {
			return Pipeline{Skip: true}
		}
		return FetchPipeline(ctx, cl, project, branch, cmd)
	}
	hit := Verdict(createRe, p.Command(), readFile, fetch)
	if hit == nil {
		return hookio.Pass()
	}
	return hookio.Deny(Reason(hit))
}

// Reason 是 deny 理由。
func Reason(hit *Hit) string {
	var r string
	switch hit.Missing {
	case "PipelineGreen":
		r = "🔴 **提 MR 前流水线必须是绿的，且绿的是分支当前 HEAD**。\n" +
			"  " + hit.Detail + "\n" +
			"  为什么拦而不是提醒：红的 MR 交出去，审阅方还得自己分辨哪条红是真问题。"
	case "Review-Found":
		r = "🔴 MR 描述里缺 `Review-Found: N` —— 这是「② 关 agent review 到底抓到了什么」的唯一数据源。\n" +
			"  数的是**确认要修并且修了**的条数（不是 reviewer 报上来的总数）；**0 也要写**——\n" +
			"  「0」和「没写」是两回事，前者是走过②关没抓到，后者是没走，混在一起这个数会被选择偏差抬高。\n" +
			"  把这一行加进描述文件再重跑。"
	default:
		r = "🔴 这看起来是**线上缺陷的修复**（分支名/标题里有 hotfix / 线上 / 故障 / P0 / 回滚），\n" +
			"  描述里要再加一行 `Escaped: N` —— 逃逸率 = 漏到线上的 ÷（review 抓到的 + 漏到线上的），\n" +
			"  没有分子就永远算不出这套流程到底拦住了几成。\n" +
			"  只算「本可以在②关抓到的」缺陷：边界漏判、并发、需求理解错。\n" +
			"  需求变更、上游改协议、环境问题**不算逃逸**，那种写 `Escaped: 0` 并在描述里说明。"
	}
	return r + "\n（判据出处：docs/process/dev-flow.md §② 关）"
}
