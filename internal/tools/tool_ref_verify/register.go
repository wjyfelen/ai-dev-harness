// Package tool_ref_verify：文档里的「工具引用」是否还成立。
//
// 为什么要有：文档里的工具表可能断言「没有工具，这一步得人来做」，而那个工具其实存在。
// 这不是知识缺口，是同步缺口：多份文档里只要有一份过期，而没有巡检覆盖这类漂移，错误就一直活着。
//
// 🔴 只读工具。不改任何文件，只输出 DRIFT 清单。
//
// 判据（刻意窄，宁可漏报不误报——误报会训练人忽略本工具）：
//
//  1. PATH_GONE / PATH_MOVED —— 文档里写的 `tools/**/*.js` 路径在所有工具仓都不存在。
//  2. FALSE_ABSENCE —— 文档断言「没有工具 / 无法自动」，但拿同一行的能力关键词去 catalog 反查**查到了**。
//  3. NOT_IN_CATALOG —— `tools/bin/` 路径存在但不在 catalog 里（WARN）。
//  4. STALE_HARD_CLAIM —— 带日期的硬断言引用的实现文件，头部自述过一次**晚于断言日期**的改造。
//  5. BARE_PATH —— 省略了 `tools/` 前缀的工具引用（WARN）。
//
// 配置（环境变量，或与钩子同一份配置文件里的同名键）：
//
//	HARNESS_HOME / --standards-root  被扫的规范仓根（默认当前目录），扫 rules/ docs/ skills/
//	HARNESS_TRV_TOOL_REPOS / toolRepos       额外的工具仓，`名=路径` 逗号分隔（本仓恒在列）
//	HARNESS_TRV_CATALOG_CMD / HARNESS_CMD_TOOL_CATALOG / commands.tool-catalog
//	                                 能力目录命令：`sh -c "<命令> \"$1\"" sh <关键词>`，输出含 {"result":[{"id","purpose"}]} 的 JSON
//	                                 不配时用内置目录：本二进制注册的全部工具的 Describe（不执行外部仓里的任何脚本）
//	HARNESS_TRV_MEMORY_DIR / memoryDir       AI 记忆目录（可选，--scope memory 时扫）
//	HARNESS_TRV_BARE_DIRS / bareToolDirs     tools/ 下的子目录名（判据 5 用，默认空 = 不查）
//	HARNESS_TRV_ABSENCE_PATTERNS / absencePatterns, HARNESS_TRV_NEGATIVE_MARKERS / negativeMarkerPatterns  追加措辞（正则片段）
//
// 退出码：0 跑完（有无 DRIFT 都是 0，看 status）/ 2 = 工具自己坏了（catalog 查询失败）。
package tool_ref_verify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "tool-ref-verify"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "文档里的工具引用还成立吗：路径存在、「没有工具」假断言、硬断言晚于实现改造", Status: registry.Implemented,
		Describe: map[string]any{
			"tool":    Name,
			"purpose": "核实文档与记忆里的工具引用是否还成立：路径存在性、「没有工具」类断言、catalog 注册、硬断言是否晚于实现改造。",
			"usage":   "harness tool tool-ref-verify [--scope all|standards|memory] [--standards-root <dir>] [--json]",
			"request": map[string]any{
				"required": []string{},
				"optional": []string{"--scope <all|standards|memory>（默认 all）",
					"--standards-root <dir>（默认 $HARNESS_HOME 或当前目录，改动验证时指向自己的 worktree）", "--json"},
			},
			"response":              map[string]any{"fields": []string{"status", "result"}, "result_path": "result"},
			"read_only":             true,
			"confirmation_required": false,
		},
		Run: run,
	})
}

// Repo 是一个工具仓。
type Repo struct{ Name, Root string }

// Loc 是某个 .js 在某个工具仓里的位置。
type Loc struct {
	Repo, Rel string
	IsEntry   bool
}

// CatalogItem 是能力目录的一项。
type CatalogItem struct {
	ID, Purpose, Text string
	IsEntry           bool
}

// Verifier 是一次运行的上下文（工具仓、目录缓存、配置）。
type Verifier struct {
	Ctx      context.Context
	C        *config.Config
	Repos    []Repo
	BareDirs []string
	builtin  []CatalogItem
	loaded   bool
}

// NewVerifier 从配置装配：本仓 + toolRepos。
func NewVerifier(ctx context.Context, c *config.Config) *Verifier {
	v := &Verifier{Ctx: ctx, C: c, Repos: []Repo{{"harness", toolutil.RepoRoot(c)}}}
	for _, x := range c.StringList("toolRepos", nil, "HARNESS_TRV_TOOL_REPOS") {
		if x == "" {
			continue
		}
		name, root := x, ""
		if i := strings.Index(x, "="); i >= 0 {
			name, root = x[:i], x[i+1:]
		}
		if strings.HasPrefix(root, "~") {
			root = c.Home() + root[1:]
		}
		v.Repos = append(v.Repos, Repo{name, root})
	}
	v.BareDirs = bareDirs(c.StringList("bareToolDirs", nil, "HARNESS_TRV_BARE_DIRS"))
	return v
}

func walkFiles(root, suffix string, fn func(p string)) {
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), suffix) {
			fn(p)
		}
		return nil
	})
}

// BasenameIndex 是所有工具仓 tools/ 下 .js 的 basename → 位置（tools/bin/ 入口排最前）。
// 🔴 工具入口一律引 bin，不引实现路径——实现路径会变而且改名不报错。
func (v *Verifier) BasenameIndex() map[string][]Loc {
	idx := map[string][]Loc{}
	for _, r := range v.Repos {
		walkFiles(filepath.Join(r.Root, "tools"), ".js", func(p string) {
			rel, _ := filepath.Rel(r.Root, p)
			rel = filepath.ToSlash(rel)
			b := filepath.Base(p)
			idx[b] = append(idx[b], Loc{Repo: r.Name, Rel: rel, IsEntry: strings.HasPrefix(rel, "tools/bin/")})
		})
	}
	for _, v := range idx {
		sort.SliceStable(v, func(i, j int) bool { return v[i].IsEntry && !v[j].IsEntry })
	}
	return idx
}

// Builtin 是内置能力目录：本二进制注册的工具 Describe。不执行任何外部仓里的脚本。
func (v *Verifier) Builtin() []CatalogItem {
	if v.loaded {
		return v.builtin
	}
	v.loaded = true
	for _, t := range registry.Tools() {
		b, _ := json.Marshal(t.Describe)
		purpose, _ := t.Describe["purpose"].(string)
		v.builtin = append(v.builtin, CatalogItem{ID: t.Name, Purpose: purpose, Text: string(b)})
	}
	return v.builtin
}

// CatalogIDs 是 tools/bin/ 入口的工具 id。
func (v *Verifier) CatalogIDs() map[string]bool {
	out := map[string]bool{}
	for _, x := range v.Builtin() {
		if x.IsEntry {
			out[x.ID] = true
		}
	}
	return out
}

// Hit 是 catalog 的一条命中。
type Hit struct{ ID, Purpose string }

// CatalogFind 拿关键词问 catalog。🔴 查失败必须返回 error，不许静默当「没有」。
func (v *Verifier) CatalogFind(keyword string) ([]Hit, error) {
	cmd := v.C.ShellCmd("tool-catalog", "HARNESS_TRV_CATALOG_CMD")
	if cmd == "" {
		var out []Hit
		for _, x := range v.Builtin() {
			if strings.Contains(x.Text, keyword) {
				out = append(out, Hit{x.ID, x.Purpose})
			}
		}
		return out, nil
	}
	r := toolutil.Shell(v.Ctx, v.C, cmd+` "$1"`, nil, 20*time.Second, keyword)
	var j struct {
		Result []struct {
			ID      any `json:"id"`
			Purpose any `json:"purpose"`
		} `json:"result"`
	}
	i := strings.Index(r.Stdout, "{")
	if r.Code != 0 || i < 0 || json.Unmarshal([]byte(r.Stdout[i:]), &j) != nil {
		// 查不到和查失败必须分开：catalog 跑不起来时不能静默当成「没有这个工具」
		return nil, fmt.Errorf("catalog '%s' 执行失败: %s", keyword, toolutil.Clip(fmt.Sprintf("退出码 %d %s", r.Code, r.Stderr), 160))
	}
	var out []Hit
	for _, x := range j.Result {
		if toolutil.Truthy(x.ID) {
			out = append(out, Hit{toolutil.JSString(x.ID), toolutil.JSString(x.Purpose)})
		}
	}
	return out, nil
}

// extendRe 把内置措辞与配置追加的正则片段并成一个正则（编译不过的片段跳过）。
func extendRe(c *config.Config, base, key, env string) *regexp.Regexp {
	parts := []string{base}
	for _, x := range c.StringList(key, nil, env) {
		if _, err := regexp.Compile(x); x != "" && err == nil {
			parts = append(parts, x)
		}
	}
	return regexp.MustCompile("(" + strings.Join(parts, "|") + ")")
}
