// Package registry 是钩子 / CI 门 / 工具的注册表。每个实现包在 init() 里注册自己，
// cmd/harness 经 internal/{hooks,checks,tools}/all 三个汇总包一次性导入全部实现。
//
// 注册即声明：事件:matcher（install 据此写 settings.json）、档位、是否访问 GitLab、
// 阳性对照载荷（默认关闭测试据此断言「真会外发」）。声明写在实现包里，不在任何中央清单里——
// 新增实现时作者只会改自己那个包，中央清单必然漏。
package registry

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// Kind 是钩子档位（与 docs/dev/hooks.md 的「拦截类 / 提醒类」两张表一致；按实际输出定：Stop 时 exit 2 拦住收尾算拦截）。
type Kind int

const (
	// Blocking 拦截类：deny / 拦一次 / Stop 拦收尾。
	Blocking Kind = iota
	// Nudge 提醒类：PostToolUse / Stop 的 exit 2 提醒、记录。
	Nudge
)

func (k Kind) String() string {
	if k == Nudge {
		return "nudge"
	}
	return "blocking"
}

// Status 是实现状态。
type Status int

const (
	// Placeholder 未实现：钩子永远放行、门与工具退出码 2。
	Placeholder Status = iota
	// Implemented 已实现：必须有带阳性对照的 _test.go（registry-check 机械检查）。
	Implemented
)

func (s Status) String() string {
	if s == Implemented {
		return "已实现"
	}
	return "未实现"
}

// HookFunc 是钩子判定函数。只经 c 访问环境变量、外部命令、HTTP、时钟；不许 panic 以外的方式退出进程。
type HookFunc func(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result

// NetProbe 是访问 GitLab 的钩子的阳性对照：在 origin=gitlab.url 主机时，按顺序喂这些标准载荷
// （internal/testkit 的载荷名），必然观察到发往 gitlab.url 主机的请求。
type NetProbe struct {
	Payloads []string // testkit 标准载荷名，按顺序喂（共用同一 stateDir）
	Expect   []string // 外发 URL 里必须出现的子串（如 "source_branch=feat%2Fx"）
	Forbid   []string // 外发 URL 里不许出现的子串（如 "source_branch=null"）
}

// Hook 是一个钩子的注册项。
type Hook struct {
	Name   string   // 注册名，也是 enabled 配置里的键
	Events []string // "PreToolUse:Bash"、"PostToolUse:Write|Edit"、"Stop"、"SessionStart" …
	Kind   Kind
	Status Status
	// HonorStopHookActive 为真时，载荷 stop_hook_active=true 由 hookrun 直接放行（防 Stop 循环）。
	HonorStopHookActive bool
	// UsesGitLab 为真表示会经 internal/gitlab 外发；Implemented 时必须给 Probe。
	UsesGitLab bool
	Probe      *NetProbe
	// TestExempt 非空 = 不要求 _test.go 的理由（registry-check 会反向检查：豁免了却有测试 → 红）。
	TestExempt string
	Run        HookFunc
}

// Env 是门与工具的运行环境。
type Env struct {
	Ctx    context.Context
	Config *config.Config
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Check 是一个 CI 门。Run 的退出码：0 干净 / 1 命中 / 2 工具自身坏了。
type Check struct {
	Name       string
	Summary    string
	Status     Status
	TestExempt string
	Run        func(e *Env) int
}

// Tool 是一个工具。Describe 是参数与返回契约的单源（`harness tool <name> --describe` 打印它的 JSON）。
type Tool struct {
	Name       string
	Summary    string
	Status     Status
	TestExempt string
	Describe   map[string]any
	Run        func(e *Env) int
}

var (
	mu     sync.Mutex
	hooks  = map[string]Hook{}
	checks = map[string]Check{}
	tools  = map[string]Tool{}
)

var (
	nameRe  = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	eventRe = regexp.MustCompile(`^(PreToolUse|PostToolUse|Stop|SubagentStop|SessionStart|SessionEnd|UserPromptSubmit|Notification|PreCompact)(?::(.+))?$`)
)

// ParseEvent 把 "PreToolUse:Write|Edit" 拆成事件与 matcher（matcher 可为空）。
func ParseEvent(spec string) (event, matcher string, err error) {
	m := eventRe.FindStringSubmatch(spec)
	if m == nil {
		return "", "", fmt.Errorf("事件声明 %q 不合法", spec)
	}
	if m[2] != "" {
		if _, err := regexp.Compile("^(?:" + m[2] + ")$"); err != nil {
			return "", "", fmt.Errorf("事件声明 %q 的 matcher 不是合法正则：%v", spec, err)
		}
	}
	return m[1], m[2], nil
}

// RegisterHook 注册钩子；名字重复 / 不合法 / 事件声明不合法 / 没有 Run → panic（init 期就暴露）。
func RegisterHook(h Hook) {
	mu.Lock()
	defer mu.Unlock()
	mustName(h.Name)
	if _, dup := hooks[h.Name]; dup {
		panic("registry: 钩子重复注册 " + h.Name)
	}
	if len(h.Events) == 0 || h.Run == nil {
		panic("registry: 钩子 " + h.Name + " 缺 Events 或 Run")
	}
	for _, ev := range h.Events {
		if _, _, err := ParseEvent(ev); err != nil {
			panic("registry: " + h.Name + "：" + err.Error())
		}
	}
	hooks[h.Name] = h
}

// RegisterCheck 注册 CI 门。
func RegisterCheck(c Check) {
	mu.Lock()
	defer mu.Unlock()
	mustName(c.Name)
	if _, dup := checks[c.Name]; dup || c.Run == nil {
		panic("registry: 门重复注册或缺 Run " + c.Name)
	}
	checks[c.Name] = c
}

// RegisterTool 注册工具。
func RegisterTool(t Tool) {
	mu.Lock()
	defer mu.Unlock()
	mustName(t.Name)
	if _, dup := tools[t.Name]; dup || t.Run == nil || len(t.Describe) == 0 {
		panic("registry: 工具重复注册、缺 Run 或缺 Describe " + t.Name)
	}
	tools[t.Name] = t
}

func mustName(n string) {
	if !nameRe.MatchString(n) {
		panic("registry: 名字不合法（要 kebab-case）：" + n)
	}
}

// Hooks 按名字排序返回全部钩子。
func Hooks() []Hook {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Hook, 0, len(hooks))
	for _, h := range hooks {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Checks 按名字排序返回全部门。
func Checks() []Check {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Check, 0, len(checks))
	for _, c := range checks {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Tools 按名字排序返回全部工具。
func Tools() []Tool {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LookupHook 按名字找钩子。
func LookupHook(name string) (Hook, bool) {
	mu.Lock()
	defer mu.Unlock()
	h, ok := hooks[name]
	return h, ok
}

// LookupCheck 按名字找门。
func LookupCheck(name string) (Check, bool) {
	mu.Lock()
	defer mu.Unlock()
	c, ok := checks[name]
	return c, ok
}

// LookupTool 按名字找工具。
func LookupTool(name string) (Tool, bool) {
	mu.Lock()
	defer mu.Unlock()
	t, ok := tools[name]
	return t, ok
}

// PackageDir 是注册项按约定所在的包目录（相对仓根）：internal/<kind>/<snake_name>。
// kind 取 "hooks" / "checks" / "tools"。
func PackageDir(kind, name string) string {
	return "internal/" + kind + "/" + strings.ReplaceAll(name, "-", "_")
}
