// Package review_standards_route：② 关 review 之前，按 diff 算出「这次必读哪几份规范」。
//
// 为什么要有：规范仓有几十份规范，reviewer 不可能全读；靠记忆挑等于没挑。
// 判据是机械的：从 diff 的文件路径 + 新增行内容匹配特征 → 命中哪几份规范。输出直接贴进 reviewer 的 prompt。
//
// 🔴 只读工具。只跑 git diff，不改任何东西。
//
// 规范仓根：$HARNESS_HOME（默认当前目录）。
// 被审仓自己的规范：恒扫 CLAUDE.md / AGENTS.md；可选 $HARNESS_REVIEW_TARGET_OWN_PATHS（冒号分隔的相对路径，
// 文件或目录）追加该仓自己的规范目录、review checklist 等，默认空。
// 仓 → 该仓特有规范：可选 $HARNESS_REVIEW_REPO_STANDARDS 指向一个 JSON 文件，
// [{"match": "<正则，匹配仓路径或远端 URL>", "standards": ["<规范仓内相对路径>", ...]}]
// 每条第一个规范所在目录下若有 review-memory.md，自动列为该仓的评审记忆。
//
// git 没配 → 跳过（status: skipped）。退出码：0 正常 / 2 = 参数错或取 diff 失败 / 1 = 意外错误。
package review_standards_route

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "review-standards-route"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "② 关 review 前按 diff 算出必读规范清单，输出可直接贴进 reviewer prompt", Status: registry.Implemented,
		Describe: map[string]any{
			"tool":    Name,
			"purpose": "按本次 diff 算出 ② 关 review 必读的规范清单，供 reviewer prompt 直接引用。",
			"usage":   "harness tool review-standards-route --repo <path> [--base <ref>|--staged]",
			"request": map[string]any{
				"required": []string{"--repo <仓库路径>"},
				"optional": []string{"--base <ref>（默认 <gitRemote>/<defaultBranch>，没配远端时 <defaultBranch>）", "--head <ref>（默认 HEAD；评估单个 commit 用 --base <c>^ --head <c>）", "--staged（改用已 add 的内容）"},
			},
			"response":  map[string]any{"fields": []string{"status", "result"}, "result_path": "result"},
			"read_only": true,
		},
		Run: run,
	})
}

type rule struct {
	std, why       string
	file, line, sk *regexp.Regexp
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// always 是恒定必读：与改了什么无关。
var always = [][2]string{
	{"docs/process/change-scope.md", "需求分支只提需求范围内的改动——越界改动绕过全部 review"},
}

// rules：[规范路径, 命中理由, 文件名正则(可空), 新增行内容正则(可空), 跳过的文件正则(可空)]。
// 🔴 第 5 列用于豁免测试文件：表驱动单测里满是 for...range，会把性能规范全带出来（噪声）；日志同理。
var testFile = re(`_test\.go$`)

var rules = []rule{
	{"docs/code/api-validation.md", "改了对外接口/入参校验", re(`(?i)(apis?|handler|controller|router)[\w-]*\.go$`),
		re(`func\s+\(\w+\s+\*?\w*(Handler|Api|API|Srv)\)|\.(POST|GET|PUT|DELETE)\(|Valid\(\)`), nil},
	{"docs/writing/api-protocol.md", "接口协议要按五段结构写（含出入参表）", re(`(?i)(apis?|handler|proto)[\w-]*\.(go|proto)$`), nil, nil},
	{"docs/code/api-update-pattern.md", "改的是已有接口/字段被弃用，注意兼容与更新模式", nil,
		re(`//\s*@?[Dd]eprecated|Deprecated:\s|\bv[2-9]/|_v[2-9]\b`), nil},
	{"docs/database/table-design.md", "动了表结构或写库", re(`(?i)\.(sql)$`), re(`(?i)CREATE\s+TABLE|ALTER\s+TABLE|ADD\s+COLUMN`), nil},
	{"docs/code/engineering-practices.md", "有 UPDATE/DELETE 或裸 SQL——UPDATE 必须先内存比对、断言影响行数",
		nil, re(`\b(UPDATE|DELETE)\s+\w|\.Exec\(|\.Raw\(|db\.Query\(`), nil},
	{"docs/ops/log-governance.md", "动了日志——级别与内容有口径", nil, re(`logger\.(Debug|Info|Warn|Error)|log\.(Print|Fatal)`), testFile},
	// 🔴 只匹配「赋值/取值上下文」的凭证，不匹配裸词——否则业务里叫 token 的概念全误报。
	{"docs/security/secrets.md", "出现凭证类赋值/取值", nil,
		re(`(?i)\b(secret|password|passwd|access_?key|private_?key|api_?key)\b\s*[:=]|os\.Getenv\(|Authorization["'\s]*[:=]`), nil},
	{"docs/security/authz.md", "涉及鉴权/权限判断分支", nil,
		re(`if\s+[^\n]*\b(permission|isAdmin|hasRole|canAccess)\b|CheckPermission\(|Authoriz\w*\(`), nil},
	{"docs/security/input-output.md", "有外部输入或对外输出", nil, re(`json\.Unmarshal|c\.ShouldBind|ioutil\.ReadAll|fmt\.Sprintf\(.*%s`), nil},
	// batch/Batch 这种裸词太松，要求真的有循环或聚合。
	{"docs/performance/checklist.md", "有循环/分页/聚合查询——性能与容量要自查", nil,
		re(`(?i)for\s+[\w,\s]*:?=?\s*range\s|LIMIT\s+\d|COUNT\(|GROUP\s+BY|IN\s*\(\s*\?`), testFile},
	{"docs/performance/gates.md", "同上：门禁口径（容量按门禁倍数估）", nil,
		re(`(?i)for\s+[\w,\s]*:?=?\s*range\s|COUNT\(|GROUP\s+BY`), testFile},
	{"docs/architecture/layering.md", "跨服务/跨层调用", nil, re(`client\.\w+\(|rpc\.|http\.(Post|Get)|grpc\.`), nil},
	{"docs/code/wire-contract.md", "动了服务间契约", re(`(?i)\.(proto|pb\.go)$`), nil, nil},
	{"docs/code/go-style.md", "Go 代码——含禁止魔鬼数字、常量化", re(`(?i)\.go$`), nil, nil},
	// 只有 docs/ 或 doc/ 下的 md 才算技术方案；随手改 README 不该触发。
	{"docs/writing/tech-design-template.md", "有技术方案文档要同步（含存量数据必答节）", re(`(?i)^docs?/`), nil, nil},
}

// Hit 是一条必读规范。
type Hit struct {
	Standard string   `json:"standard"`
	Why      string   `json:"why"`
	Exists   bool     `json:"exists"`
	Evidence []string `json:"evidence"`
}

type repoStd struct {
	re   *regexp.Regexp
	stds []string
}

// loadRepoStd 读 $HARNESS_REVIEW_REPO_STANDARDS（JSON）；读不了 / 正则不合法 → error。
func loadRepoStd(c *config.Config) ([]repoStd, error) {
	f := c.Env("HARNESS_REVIEW_REPO_STANDARDS")
	if f == "" {
		return nil, nil
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	var arr []struct {
		Match     string   `json:"match"`
		Standards []string `json:"standards"`
	}
	if err := json.Unmarshal(b, &arr); err != nil {
		return nil, err
	}
	out := make([]repoStd, 0, len(arr))
	for _, x := range arr {
		r, err := regexp.Compile(x.Match)
		if err != nil {
			return nil, err
		}
		out = append(out, repoStd{r, x.Standards})
	}
	return out, nil
}

var (
	diffHead  = re(`^diff --git a/(.+?) b/(.+)$`)
	commentRe = re(`^\s*(//|\*|#|--)`)
)

// fileLines 是「文件 → 新增行」（保序）。只看新增行——删除行里的旧写法不该触发规范。
type fileLines struct {
	order []string
	lines map[string][]string
}

func parseDiff(diff string) fileLines {
	fl := fileLines{lines: map[string][]string{}}
	cur := ""
	for _, line := range strings.Split(diff, "\n") {
		if m := diffHead.FindStringSubmatch(line); m != nil {
			cur = m[2]
			if _, ok := fl.lines[cur]; !ok {
				fl.order = append(fl.order, cur)
				fl.lines[cur] = []string{}
			}
			continue
		}
		if cur != "" && strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			fl.lines[cur] = append(fl.lines[cur], line[1:])
		}
	}
	return fl
}

type hits struct {
	std  string
	list []*Hit
}

func (h *hits) push(rel, why, ev string) {
	for _, x := range h.list {
		if x.Standard == rel {
			if ev != "" && !containsStr(x.Evidence, ev) {
				x.Evidence = append(x.Evidence, ev)
			}
			return
		}
	}
	hit := &Hit{Standard: rel, Why: why, Exists: exists(filepath.Join(h.std, rel)), Evidence: []string{}}
	if ev != "" {
		hit.Evidence = append(hit.Evidence, ev)
	}
	h.list = append(h.list, hit)
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// evidence 判一条规则：先看文件名，再看各文件新增的非注释行。
func evidence(r rule, files []string, fl fileLines) string {
	if ev := fileEvidence(r, files); ev != "" {
		return ev
	}
	if r.line == nil {
		return ""
	}
	for _, f := range fl.order {
		if r.sk != nil && r.sk.MatchString(f) {
			continue
		}
		if hit, ok := firstCodeHit(r.line, fl.lines[f]); ok {
			return fmt.Sprintf("%s 新增行含 %s", f, toolutil.Marshal(toolutil.Clip(strings.TrimSpace(hit), 50), 0))
		}
	}
	return ""
}

func fileEvidence(r rule, files []string) string {
	if r.file == nil {
		return ""
	}
	for _, f := range files {
		if r.file.MatchString(f) && (r.sk == nil || !r.sk.MatchString(f)) {
			return "文件 " + f
		}
	}
	return ""
}

// firstCodeHit：🔴 跳过纯注释行——注释里提到 UPDATE 不等于代码里有 UPDATE。
func firstCodeHit(re *regexp.Regexp, lines []string) (string, bool) {
	for _, l := range lines {
		if !commentRe.MatchString(l) && re.MatchString(l) {
			return l, true
		}
	}
	return "", false
}

// Route 按文件清单与 diff 算出必读规范（不含仓匹配与被审仓自己的规范）。
func Route(std string, files []string, diff string) []*Hit {
	h := &hits{std: std}
	for _, a := range always {
		h.push(a[0], a[1], "恒定必读")
	}
	fl := parseDiff(diff)
	for _, r := range rules {
		if ev := evidence(r, files, fl); ev != "" {
			h.push(r.std, r.why, ev)
		}
	}
	return h.list
}

const memoryWhyFmt = "本仓评审记忆（%s，第 3 层业务防坑，冲突时优先级最高）：只用「状态：已生效」条目；既压误报也提示要多查的风险；结论末尾附「评审记忆命中表」，逐条写命中与否、据此报了什么/没报什么"

// addRepoStandards 按「路径 + 远端 URL」认仓（目录名 ≠ 仓库身份：worktree 目录永远不命中路径尾）。
func addRepoStandards(h *hits, rs []repoStd, repo, identity string) {
	base := filepath.Base(repo)
	for _, x := range rs {
		if !x.re.MatchString(identity) && !x.re.MatchString(strings.TrimSuffix(identity, ".git")) {
			continue
		}
		for _, rel := range x.stds {
			h.push(rel, "本仓服务特有规范（"+base+"）", "仓库匹配（路径或 remote）")
		}
		if len(x.stds) == 0 {
			continue // 空列表：没有评审记忆可读，直接跳过
		}
		// 🔴 按仓存、只在文件存在时才进清单——还没攒出第一条的仓不该在 missing_files 里报噪音。
		memory := filepath.Join(filepath.Dir(x.stds[0]), "review-memory.md")
		if exists(filepath.Join(h.std, memory)) {
			h.push(memory, fmt.Sprintf(memoryWhyFmt, base), "仓库匹配（路径或 remote）")
		}
	}
}

// targetOwn 收被审仓自己的规范：恒扫 CLAUDE.md / AGENTS.md，外加 $HARNESS_REVIEW_TARGET_OWN_PATHS。
func targetOwn(c *config.Config, repo string) []*Hit {
	type own struct{ rel, why string }
	list := []own{{"CLAUDE.md", "被审仓自己的 CLAUDE.md"}, {"AGENTS.md", "被审仓自己的 AGENTS.md"}}
	for _, x := range strings.Split(c.Env("HARNESS_REVIEW_TARGET_OWN_PATHS"), ":") {
		if x = strings.TrimSpace(x); x != "" {
			list = append(list, own{x, "被审仓自己的规范（$HARNESS_REVIEW_TARGET_OWN_PATHS 配置）"})
		}
	}
	out := []*Hit{}
	for _, o := range list {
		abs := filepath.Join(repo, o.rel)
		st, err := os.Stat(abs)
		if err != nil {
			continue
		}
		if !st.IsDir() {
			out = append(out, &Hit{Standard: o.rel, Why: o.why, Exists: true, Evidence: []string{"被审仓内"}})
			continue
		}
		ents, _ := os.ReadDir(abs)
		for _, f := range ents {
			if strings.HasSuffix(f.Name(), ".md") {
				out = append(out, &Hit{Standard: filepath.Join(o.rel, f.Name()), Why: o.why, Exists: true, Evidence: []string{"被审仓内"}})
			}
		}
	}
	return out
}

var unconditional = []string{
	"- 无条件动作一：对本次 diff 触及的每一个字段 / JSON key / 表列，git grep 它在全仓的所有写入点，逐个判定「写库 / 只是读出来塞响应」，写库的不止一处时报告是否都接入了本次新增的处理。逐条列出，无论有没有问题。",
	"- 无条件动作二：对本次 diff 新增的每一个常量值（字符串字面量）和每一个新函数，git grep 全仓同值字面量与同一个 key 的读取 / 解析代码，逐个列出已有定义，判定「是不是又写了一份」。逐条列出，无论有没有重复。",
	// 决定 IO 次数的代码常在 diff 外；定级要求写进动作本身。
	"- 无条件动作三：对本次 diff 新增的每一处 IO（查库 / Redis / HTTP / RPC / MQ produce，含经 facade、服务客户端等封装的调用，以及本次新调用的既有函数内部的 IO），沿调用方逐层向上追到入口（handler / consumer / job），列出途经的每一个 for / range（包括 diff 外未改动的老代码），判定「这处 IO 是否在循环内被执行」「循环各轮的参数是否相同（同参重复调用）」「上游是否已经取过同样的数据」。逐条列出，无论是否在循环内；判为在实时请求路径的循环内的，必须同时进发现表并至少定 P1（docs/code/engineering-practices.md §1.1 是强制红线，不是性能建议），不许只留在本动作的表里或标 P2。",
	// 冲突优先级放进 snippet 本身（note 只给主 agent 看，进不了 reviewer prompt）。
	"- 以上判据分三层：通用（docs/，所有团队成立）/ 工程级（被审仓自己的规范 + 该仓特有规范）/ 业务防坑（该仓的 review-memory.md）。" +
		"冲突时越具体越优先：评审记忆 > 被审仓自己的规范 > 该仓特有规范 > 规范仓 docs/",
}

func snippet(repo, std string, own, must []*Hit) string {
	var ls []string
	for _, h := range own {
		ls = append(ls, "- "+filepath.Join(repo, h.Standard)+" —— "+h.Why)
	}
	for _, h := range must {
		if h.Exists {
			ls = append(ls, "- "+std+"/"+h.Standard+" —— "+h.Why)
		}
	}
	return strings.Join(append(ls, unconditional...), "\n")
}

type failure struct {
	Status string            `json:"status"`
	Error  map[string]string `json:"error"`
}

func fail(e *registry.Env, code, msg, detail string, exit int) int {
	er := map[string]string{"code": code, "message": msg}
	if detail != "" {
		er["detail"] = detail
	}
	toolutil.PrintJSON(e.Stdout, failure{"failed", er})
	return exit
}

// gitTimeout 是每次 git 调用的上限：卡住的 git（锁、网络盘）不许把工具挂死。
const gitTimeout = 2 * time.Minute

type request struct {
	repo, base, head string
	staged           bool
}

func (r request) diffs(ctx context.Context, c *config.Config) (string, string, error) {
	git := func(args ...string) (string, error) { return toolutil.Git(ctx, c, r.repo, gitTimeout, args...) }
	nameArgs, diffArgs := []string{"diff", "--cached", "--name-only"}, []string{"diff", "--cached", "-U0"}
	if !r.staged {
		// 🔴 必须能指定 --head：只写 --base 时是 base...HEAD，评估的是「到当前」而不是某个 commit。
		rng := r.base + "..." + r.head
		nameArgs, diffArgs = []string{"diff", "--name-only", rng}, []string{"diff", "-U0", rng}
	}
	names, err := git(nameArgs...)
	if err != nil {
		return "", "", err
	}
	diff, err := git(diffArgs...)
	return names, diff, err
}

func run(e *registry.Env) int {
	c := e.Config
	rawRepo := toolutil.Val(e.Args, "--repo", "")
	if strings.HasPrefix(rawRepo, "~") {
		rawRepo = c.Home() + rawRepo[1:]
	}
	repo, _ := filepath.Abs(rawRepo)
	if rawRepo == "" || !exists(repo) {
		return fail(e, "MISSING_INPUT", "--repo 必填且要存在", "", 2)
	}
	if c.Cmd("git") == "" {
		toolutil.Skip(e.Stderr, "git（HARNESS_CMD_GIT / commands.git）")
		fmt.Fprintln(e.Stdout, `{"status":"skipped","reason":"未配置 git"}`)
		return 0
	}
	req := request{repo: repo, staged: toolutil.Has(e.Args, "--staged"), head: toolutil.Val(e.Args, "--head", "HEAD")}
	def := toolutil.RemoteRef(e.Ctx, c, toolutil.RepoRoot(c))
	if def == "" {
		def = toolutil.DefaultBranch(e.Ctx, c, toolutil.RepoRoot(c))
	}
	req.base = toolutil.Val(e.Args, "--base", def)
	names, diff, err := req.diffs(e.Ctx, c)
	if err != nil {
		return fail(e, "DIFF_FAILED", fmt.Sprintf("取 diff 失败（base=%s head=%s 存在吗？先 git fetch）", req.base, req.head), toolutil.Clip(err.Error(), 200), 2)
	}
	if err := emit(e, req, names, diff); err != nil {
		return fail(e, "UNEXPECTED", toolutil.Clip(err.Error(), 300), "", 1)
	}
	return 0
}

func emit(e *registry.Env, req request, names, diff string) error {
	c := e.Config
	std := toolutil.RepoRoot(c)
	var files []string
	for _, f := range strings.Split(names, "\n") {
		if f != "" {
			files = append(files, f)
		}
	}
	h := &hits{std: std, list: Route(std, files, diff)}
	rs, err := loadRepoStd(c)
	if err != nil {
		return err
	}
	identity := req.repo
	if r := c.GitRemoteOrEmpty(); r != "" {
		if u, err := toolutil.Git(e.Ctx, c, req.repo, gitTimeout, "remote", "get-url", r); err == nil {
			identity += " " + strings.TrimSpace(u)
		}
	}
	addRepoStandards(h, rs, req.repo, identity)
	own := targetOwn(c, req.repo)
	missing := []string{}
	for _, x := range h.list {
		if !x.Exists {
			missing = append(missing, x.Standard)
		}
	}
	base, head := req.base, req.head
	if req.staged {
		base, head = "(staged)", "(staged)"
	}
	toolutil.PrintJSON(e.Stdout, output{SchemaVersion: "1", Tool: Name, Status: "success",
		Request: reqOut{Repo: req.repo, Base: base, Head: head, ChangedFiles: len(files)},
		Result: resultOut{StandardsRoot: std, MustRead: h.list, MissingFiles: missing, TargetRepoStandards: own,
			PromptSnippet: snippet(req.repo, std, own, h.list),
			Note:          "把 prompt_snippet 原样贴进 reviewer prompt，要求它逐条核；范围只能用「必须查什么」表达（dev-flow ② 关红线）。"}})
	return nil
}

type reqOut struct {
	Repo         string `json:"repo"`
	Base         string `json:"base"`
	Head         string `json:"head"`
	ChangedFiles int    `json:"changed_files"`
}

type resultOut struct {
	StandardsRoot       string   `json:"standards_root"`
	MustRead            []*Hit   `json:"must_read"`
	MissingFiles        []string `json:"missing_files"`
	TargetRepoStandards []*Hit   `json:"target_repo_standards"`
	PromptSnippet       string   `json:"prompt_snippet"`
	Note                string   `json:"note"`
}

type output struct {
	SchemaVersion string    `json:"schema_version"`
	Tool          string    `json:"tool"`
	Status        string    `json:"status"`
	Request       reqOut    `json:"request"`
	Result        resultOut `json:"result"`
}
