// Package registry_check 是「注册表一致性」门：钩子 / 门 / 工具有没有包、有没有带阳性对照的测试、
// 门有没有挂进 CI、有没有登记、钩子源码里的命令正则有没有锚定。
//
// 判据（任一不满足即命中，退出码 1）：
//
//	① 每个注册项在约定目录 internal/<hooks|checks|tools>/<snake_name> 下有包
//	② 已实现项（Status=Implemented）的包里有 _test.go，含 func Test 与非空的 `@positive-control:` 说明；
//	   或在注册项里写了 TestExempt 理由 —— 豁免了却已有测试 → 也红（豁免会腐烂，不删就是静默后门）
//	③ internal/{hooks,checks,tools} 的非测试源码不许绕过注入点：不许 import os/exec、net、net/http、syscall，
//	   不许调 os.Getenv / LookupEnv / Environ / Setenv / Unsetenv / Exit（外部调用一律经 config 注入，
//	   否则 default-off 测试的外发陷阱拦不到、HARNESS_SELF_TEST 之类的残留变量能绕开开关）
//	④ 访问 GitLab 的已实现钩子必须声明阳性对照（Probe）
//	⑤ 已实现的门必须被 CI 配置调用（.gitlab-ci.yml 或 .github/workflows/*.yml 出现 `harness check <名>`）
//	⑥ 每个钩子名在 docs/dev/hooks.md 出现、每个工具名在 docs/dev/tools.md 出现（找不到它 = 等于没有）；
//	   有该类注册项而登记页不存在也红（登记页被挪走时不许静默跳过）
//	⑦ 钩子源码里识别 git commit / push 的正则字面量带起始锚时，必须认环境变量前缀（`\w+=`）或用宽松前导 `(?:^|\s)`
//
// 用法：harness check registry-check [仓根，默认 .]
// 退出码：0 干净 / 1 命中 / 2 工具自身坏了（仓根不对、源码解析失败）
package registry_check

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "registry-check"

// HooksDoc / ToolsDoc 是钩子、工具的登记页（相对仓根）。
const (
	HooksDoc = "docs/dev/hooks.md"
	ToolsDoc = "docs/dev/tools.md"
)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "注册表一致性：包在、测试在、不绕注入点、阳性对照、挂进 CI、README 登记、命令正则认前缀",
		Status: registry.Implemented, Run: run,
	})
}

// Item 是一个注册项的扁平视图（便于测试构造）。
type Item struct {
	Kind        string // hooks / checks / tools
	Name        string
	Implemented bool
	TestExempt  string
	UsesGitLab  bool
	HasProbe    bool
}

// Items 把当前注册表拍平。
func Items() []Item {
	var out []Item
	for _, h := range registry.Hooks() {
		out = append(out, Item{Kind: "hooks", Name: h.Name, Implemented: h.Status == registry.Implemented, TestExempt: h.TestExempt,
			UsesGitLab: h.UsesGitLab, HasProbe: h.Probe != nil && len(h.Probe.Payloads) > 0})
	}
	for _, c := range registry.Checks() {
		out = append(out, Item{Kind: "checks", Name: c.Name, Implemented: c.Status == registry.Implemented, TestExempt: c.TestExempt})
	}
	for _, t := range registry.Tools() {
		out = append(out, Item{Kind: "tools", Name: t.Name, Implemented: t.Status == registry.Implemented, TestExempt: t.TestExempt})
	}
	return out
}

// Report 是一次检查的结果。
type Report struct {
	Violations   []string
	Placeholders map[string][]string // kind → 未实现名单
}

// Scan 对仓根 root 跑全部判据。error 表示工具自身坏了（退出码 2）。
func Scan(root string, items []Item) (*Report, error) {
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return nil, fmt.Errorf("%s 不是仓根（没有 go.mod）", root)
	}
	rep := &Report{Placeholders: map[string][]string{}}
	for _, it := range items {
		if !it.Implemented {
			rep.Placeholders[it.Kind] = append(rep.Placeholders[it.Kind], it.Name)
		}
		rep.Violations = append(rep.Violations, checkItem(root, it)...)
	}
	src, err := scanSources(root)
	if err != nil {
		return nil, err
	}
	rep.Violations = append(rep.Violations, src...)
	rep.Violations = append(rep.Violations, checkMounted(root, items)...)
	rep.Violations = append(rep.Violations, checkReadmes(root, items)...)
	sort.Strings(rep.Violations)
	return rep, nil
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	rep, err := Scan(root, Items())
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 %s 自身坏了：%v\n", Name, err)
		return 2
	}
	for _, v := range rep.Violations {
		fmt.Fprintln(e.Stdout, "🔴 "+v)
	}
	for _, k := range []string{"hooks", "checks", "tools"} {
		if n := len(rep.Placeholders[k]); n > 0 {
			fmt.Fprintf(e.Stdout, "🚧 %s 未实现 %d 个（占位，不计违规）：%v\n", k, n, rep.Placeholders[k])
		}
	}
	if len(rep.Violations) > 0 {
		fmt.Fprintf(e.Stdout, "🔴 %s：%d 处不合规\n", Name, len(rep.Violations))
		return 1
	}
	fmt.Fprintf(e.Stdout, "✅ %s：全部合规\n", Name)
	return 0
}
