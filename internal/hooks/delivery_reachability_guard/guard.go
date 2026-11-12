// Package delivery_reachability_guard：§0.6 的**交付侧**回扫 —— 写完 ≠ 到位。
//
// 事件：Stop。**只提醒，不拦**（stderr + exit 0：内容写了是对的，缺的是最后那一步没落地）。
//
// 已有的门都在「写的那一刻」触发，判的是「这段文字该不该写在这里」；而「写完」到「真的到位」之间
// 还隔着几步，每一步都可能停住，**停住时和做完了长得一模一样**：
//   - 规则写进规范仓，但 MR 一直 opened → 对下一轮等于不存在
//   - 钩子写好并 @register 了，但 settings.json 没注册 → 永远不会触发
//   - CI 门写好了，但没挂进任何 job 的 script → 永远不会跑
//   - memory 里放了「详见 X」的指针，而 X 在一个未合的分支上 → 两头都不落地
//
// 判据（本轮 transcript 里出现过下列产出 → 收尾时回扫它的可达载体是否真的到位）：
//
//	| 产出 | 回扫什么 |
//	|---|---|
//	| 新增/改了钩子文件（hookFilePattern） | settings.json 里有没有它的条目（按 @register 逐条比） |
//	| 新增了 CI 门文件（ciGatePattern）     | 有没有被某个 job 的 script 调用 |
//	| 改了规则仓的 .md     | 本轮推过的分支，MR 合了没（opened = 还没生效） |
//	| memory 里写了「详见/见 <路径>」 | 那个路径在 <remote>/<默认分支> 上存不存在 |
//
// 判据的边界：**只报「能机械确认没到位的」**，报不准的一律不报 —— 这道门每轮 Stop 都跑，误报会被学会忽略。
// 逃生门：本轮回复里写了「未合 / 待合 / 等用户点」等字样即认为已如实交代，不再提醒。
//
// 可配置：settingsPath（钩子注册文件，默认空 = 不判注册）、ruleRepos（规则 / 知识仓的本地克隆路径）、
// ciRepo + ciConfigFiles（CI 门挂载文件，默认空 = 不判挂载）、commands.git（默认空 = 不查 main / 分支）、
// gitRemote / defaultBranch（远端名与主干名）、hookFilePattern / ciGatePattern（钩子与 CI 门的路径约定，默认空 = 不回扫这两类）、
// disclosurePattern（「已如实交代」的措辞）。MR 状态经 internal/gitlab 真查，没接入 GitLab 则判据 ④ 不报。
//
// 一律 fail-open：读不到 transcript、git 不可用、任何异常 → 放行。
package delivery_reachability_guard

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "delivery-reachability-guard"

const apiTimeout = 4 * time.Second

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"Stop"}, Kind: registry.Nudge, Status: registry.Implemented,
		UsesGitLab: true,
		Probe:      &registry.NetProbe{Payloads: []string{"stop"}},
		Run:        run,
	})
}

var (
	defDisclosureRe = regexp.MustCompile(`(?i)未合|待合|尚未合入|未注册|not merged|opened`)
	registerRe      = regexp.MustCompile(`(?m)^// @register (.+)$`)
	readmeRe        = regexp.MustCompile(`README`)
	memoryFileRe    = regexp.MustCompile(`/memory/[^/]+\.md$`)
	memoryIndexRe   = regexp.MustCompile(`MEMORY\.md$`)
	pointerRe       = regexp.MustCompile("(?:详见|正文在|规则正文[^\\n]{0,8})[^\\n]*?`?([\\w.-]+/[\\w./-]+\\.md)`?")
)

// MRState 是判据 ④ 查到的 MR 状态。
type MRState struct {
	State    string
	IID      int
	Repo     string
	RuleRepo bool
}

// Deps 是判定的全部外部依赖（测试直接喂假值）。
type Deps struct {
	ReadFile     func(string) string
	Settings     map[string]any // nil = 没配 settingsPath 或读不到 → 判据 ① 不跑
	SettingsPath string         // 文案里的路径；空 = "settings.json"
	MRStateOf    func(string) *MRState
	ExistsOnMain func(string) bool
	CIMentions   func(string) bool
	CIFiles      []string
	HookFileRe   *regexp.Regexp
	CIGateRe     *regexp.Regexp
}

// Reg 是一条注册：事件 + matcher。
type Reg struct{ Event, Matcher string }

// DeclaredRegistrations 是钩子文件声明的 @register 条目。
func DeclaredRegistrations(src string) []Reg {
	m := registerRe.FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	var out []Reg
	for _, spec := range strings.Fields(m[1]) {
		parts := strings.Split(spec, ":")
		r := Reg{Event: parts[0]}
		if len(parts) > 1 {
			r.Matcher = parts[1]
		}
		out = append(out, r)
	}
	return out
}

// RegisteredIn 是 settings.json 里这个钩子文件已注册的条目（command 里含文件名即算）。
func RegisteredIn(settings map[string]any, file string) []Reg {
	hooks, _ := settings["hooks"].(map[string]any)
	var out []Reg
	for ev, arr := range hooks {
		groups, _ := arr.([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			matcher, _ := gm["matcher"].(string)
			hs, _ := gm["hooks"].([]any)
			for _, h := range hs {
				hm, _ := h.(map[string]any)
				if cmd, _ := hm["command"].(string); strings.Contains(cmd, file) {
					out = append(out, Reg{ev, matcher})
				}
			}
		}
	}
	return out
}

// Verdict 是核心判定：返回要提醒的条目，空 = 一切到位。
func Verdict(touched, pushed []string, d Deps) []string {
	var msgs []string
	for _, p := range touched {
		msgs = append(msgs, hookMsg(p, d)...)
		msgs = append(msgs, ciMsg(p, d)...)
		msgs = append(msgs, memoryMsg(p, d)...)
	}
	// ④ 规则仓的改动推了分支，MR 合了没
	for _, br := range pushed {
		st := d.MRStateOf(br)
		if st != nil && st.State != "" && st.State != "merged" && st.RuleRepo {
			msgs = append(msgs, "⏳ "+st.Repo+" 的 "+br+" 改了规则/知识，MR !"+strconv.Itoa(st.IID)+" 还是 **"+st.State+"**。\n"+
				"   §0.6：没合入的规则对下一轮等于不存在。允许自合的仓：流水线全绿 + 无冲突就合（rules/always-on.md §6.5）。")
		}
	}
	return msgs
}

// ① 钩子：@register 声明的条目，settings.json 里有没有
func hookMsg(p string, d Deps) []string {
	if d.Settings == nil || d.HookFileRe == nil || !d.HookFileRe.MatchString(p) || readmeRe.MatchString(p) {
		return nil
	}
	src := d.ReadFile(p)
	if src == "" {
		return nil
	}
	missing := missingRegs(DeclaredRegistrations(src), RegisteredIn(d.Settings, filepath.Base(p)))
	if len(missing) == 0 {
		return nil
	}
	sp := d.SettingsPath
	if sp == "" {
		sp = "settings.json"
	}
	return []string{"🔴 " + filepath.Base(p) + " 声明了 " + strings.Join(missing, " / ") + "，" +
		"但 settings.json 里没有 —— **这个钩子不会触发**。\n" +
		"   跑 `harness install --apply` 重新对齐（会先备份），或按 ai-dev-harness 的 docs/dev/hooks.md 注册示例手工补进 " + sp + "。"}
}

// missingRegs 是声明了却没注册的条目（"事件" 或 "事件:matcher"）；matcher 不一致也算没注册。
func missingRegs(want, have []Reg) []string {
	var missing []string
	for _, w := range want {
		if !hasReg(have, w) {
			s := w.Event
			if w.Matcher != "" {
				s += ":" + w.Matcher
			}
			missing = append(missing, s)
		}
	}
	return missing
}

func hasReg(have []Reg, w Reg) bool {
	for _, h := range have {
		if h.Event == w.Event && h.Matcher == w.Matcher {
			return true
		}
	}
	return false
}

// ② CI 门：有没有被某个 job 的 script 调用
func ciMsg(p string, d Deps) []string {
	if d.CIGateRe == nil || !d.CIGateRe.MatchString(p) {
		return nil
	}
	base := filepath.Base(p)
	if d.CIMentions(base) {
		return nil
	}
	return []string{"🔴 CI 门 " + base + " 没有被任何 job 的 script 调用 —— **这道门永远不会跑**。\n" +
		"   挂进 " + strings.Join(d.CIFiles, " / ") + " 里某个 job。"}
}

// ③ memory 里的指针：指向的东西在不在 main 上
func memoryMsg(p string, d Deps) []string {
	if !memoryFileRe.MatchString(p) || memoryIndexRe.MatchString(p) {
		return nil
	}
	m := pointerRe.FindStringSubmatch(d.ReadFile(p))
	if m == nil || d.ExistsOnMain(m[1]) {
		return nil
	}
	return []string{"🔴 " + filepath.Base(p) + " 指向 " + m[1] + "，但它**不在 main 上** —— 指针和正文两头都不落地。\n" +
		"   要么把正文那个 MR 合掉，要么在 memory 里写清「正文在未合的 MR X 里」。"}
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.TranscriptPath == "" {
		return hookio.Pass()
	}
	b, err := os.ReadFile(p.TranscriptPath)
	if err != nil {
		return hookio.Pass()
	}
	lines := strings.Split(string(b), "\n")
	disc := c.Regex("disclosurePattern", defDisclosureRe, "HARNESS_DISCLOSURE_PATTERN", "i")
	if AlreadyDisclosed(lines, disc) {
		return hookio.Pass() // 已如实交代，不再吵
	}
	touched := ExtractTouched(lines)
	pushed := ExtractPushedBranches(lines)
	if len(touched) == 0 && len(pushed) == 0 {
		return hookio.Pass()
	}
	// origin 主机不一致时 internal/gitlab 说的那一行（记录档：stderr + exit 0）
	var warns []string
	msgs := Verdict(touched, pushed, runtimeDeps(ctx, c, func(m string) { warns = append(warns, m) }))
	pre := ""
	if len(warns) > 0 {
		pre = strings.Join(warns, "\n") + "\n"
	}
	if len(msgs) == 0 {
		if pre != "" {
			return hookio.Note(pre)
		}
		return hookio.Pass()
	}
	for i, m := range msgs {
		msgs[i] = "  " + m
	}
	return hookio.Note(pre + "⚠️ 交付可达性回扫（§0.6，只提醒不拦）——**写完 ≠ 到位**：\n\n" +
		strings.Join(msgs, "\n\n") +
		"\n\n为什么拦在收尾这一刻：已有的门都在「写的那一刻」判「该不该写在这里」，\n" +
		"而写完到真的到位之间还隔着 MR 合并 / 钩子注册 / 挂进 CI —— 每一步都可能停住，\n" +
		"**停住时和做完了长得一模一样**。\n" +
		"已如实交代「未合 / 待合 / 等你点」的，本门不再提醒。\n")
}

// runtimeDeps 是真实依赖：文件、settings、CI 挂载文件、git、GitLab。
func runtimeDeps(ctx context.Context, c *config.Config, warn func(string)) Deps {
	sp := c.Path("settingsPath", "", "HARNESS_SETTINGS_PATH")
	ruleRepos := c.PathList("ruleRepos", nil, "HARNESS_RULE_REPOS")
	d := Deps{
		ReadFile:     readFile,
		SettingsPath: sp,
		CIFiles:      c.StringList("ciConfigFiles", nil, "HARNESS_CI_CONFIG_FILES"),
		HookFileRe:   c.Regex("hookFilePattern", nil, "HARNESS_HOOK_FILE_PATTERN", ""),
		CIGateRe:     c.Regex("ciGatePattern", nil, "HARNESS_CI_GATE_PATTERN", ""),
	}
	if sp != "" { // 没配 settingsPath 或读不到 → nil，判据 ① 不跑（判不了就不报）
		var s map[string]any
		if b, err := os.ReadFile(sp); err == nil && json.Unmarshal(b, &s) == nil {
			d.Settings = s
		}
	}
	ciRepo := c.Path("ciRepo", "", "HARNESS_CI_REPO")
	d.CIMentions = func(base string) bool { return ciMentions(ciRepo, d.CIFiles, base) }
	d.ExistsOnMain = func(rel string) bool { return existsOnMain(ctx, c, ruleRepos, rel) }
	d.MRStateOf = func(br string) *MRState { return mrStateOf(ctx, c, ruleRepos, br, warn) }
	return d
}

func readFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func ciMentions(ciRepo string, files []string, base string) bool {
	if ciRepo == "" || len(files) == 0 {
		return true // 没配 CI 仓 / 挂载文件 → 判不了，不报
	}
	for _, f := range files {
		if strings.Contains(readFile(filepath.Join(ciRepo, f)), base) {
			return true
		}
	}
	return false
}

func isRepo(d string) bool {
	_, err := os.Stat(filepath.Join(d, ".git"))
	return err == nil
}

func existsOnMain(ctx context.Context, c *config.Config, repos []string, rel string) bool {
	if len(repos) == 0 || c.Cmd("git") == "" {
		return true // 没配规则仓或 git → 判不了，不报
	}
	r := c.GitRemote()
	for _, d := range repos {
		if !isRepo(d) {
			continue
		}
		for _, b := range c.DefaultBranches(ctx, d) {
			if out, err := gitx.Run(ctx, c, d, "ls-tree", r+"/"+b, "--", rel); err == nil && out != "" {
				return true
			}
		}
	}
	return false
}

// mrStateOf：只查规则/知识仓，业务仓的 MR 归 mr-mergeable-nudge 管，不重复吵。
// MR 状态一律经 internal/gitlab 真查；没接入 / 查不到 → nil（判不了就不报，不臆造 opened）。
func mrStateOf(ctx context.Context, c *config.Config, repos []string, br string, warn func(string)) *MRState {
	if c.Cmd("git") == "" {
		return nil
	}
	cl := gitlab.New(c, gitlab.Options{Tag: Name, Warn: warn})
	if !cl.Configured() {
		return nil
	}
	for _, d := range repos {
		if !isRepo(d) {
			continue
		}
		remote, err := gitx.Run(ctx, c, d, "remote", "get-url", c.GitRemote())
		if err != nil || remote == "" {
			continue
		}
		proj, ok := cl.ForRemote(remote)
		if !ok {
			continue
		}
		if mr := latestMR(ctx, cl, proj, br); mr != nil {
			return &MRState{State: mr.State, IID: mr.IID, Repo: filepath.Base(d), RuleRepo: true}
		}
	}
	return nil
}

type mrItem struct {
	State string `json:"state"`
	IID   int    `json:"iid"`
}

func latestMR(ctx context.Context, cl *gitlab.Client, proj, br string) *mrItem {
	ctx2, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	r := cl.GetJSON(ctx2, "/projects/"+url.PathEscape(proj)+"/merge_requests?source_branch="+url.QueryEscape(br)+
		"&order_by=updated_at&sort=desc&per_page=1")
	var list []mrItem
	if !r.OK || json.Unmarshal(r.Data, &list) != nil || len(list) == 0 {
		return nil
	}
	return &list[0]
}
