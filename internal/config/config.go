// Package config 是钩子 / 门 / 工具共用的配置入口。
//
// 所有「团队专属常量」（代码托管地址、仓名单、工具命令形态、状态目录）都从这里取，源码里不写死。
//
// 取值顺序（先到先得）：
//  1. 环境变量（名字由各调用点的 env 参数给出；🔴 **只认 `HARNESS_` 前缀**，别的名字一律不读，
//     防止 `NOTIFY_CMD`、`CI_*` 这类常见变量名被无意撞上后覆盖配置或被 `sh -c` 执行）
//  2. 配置文件：$HARNESS_HOOKS_CONFIG（设了就**只**读它）；否则 $HARNESS_HOME/config.json → ~/.claude/hooks-config.json
//  3. 调用点给的默认值
//
// 🔴 外部调用一律来自配置：命令（git / go / lint …）、识别命令用的正则、状态目录与各类路径，
// 默认值都是空 = 该能力关闭，用到它的钩子直接放行（零输出 exit 0）。
// 🔴 没有任何「自检模式」开关：测试直接构造 Options（注入环境变量 / 配置 / Runner / Transport），
// 生产路径不存在可被环境变量打开的后门。
// 环境变量 HARNESS_SELF_TEST 不被读取。
// 一律 fail-open：配置文件不存在 / 解析失败 / 顶层不是对象 → 按空配置处理。
package config

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// Options 构造 Config 的注入点。零值 = 生产行为（读真实环境变量、真实文件系统、真实执行）。
type Options struct {
	// Env 非 nil 时作为**全部**环境变量（测试用，等价于 `env -i`）；nil = 读进程环境。
	Env map[string]string
	// Home 覆盖 HOME；空 = 环境变量 HOME → os.UserHomeDir()。
	Home string
	// Runner 执行外部命令；nil = sysexec.OS{}。
	Runner sysexec.Runner
	// Transport 是全部 HTTP 外发的底层传输；nil = 调用时取 http.DefaultTransport。
	Transport http.RoundTripper
	// Now 是时钟；nil = time.Now。
	Now func() time.Time
	// Cwd 是当前工作目录（判「配置文件是不是在项目里」用）；空 = os.Getwd()。
	Cwd string
}

// Config 是一次进程内的只读配置视图。
type Config struct {
	opts Options
	home string
	data map[string]any
	file string // 实际读到的配置文件（Expand 后）；空 = 没读到
}

// Load 按取值顺序装配配置。不会失败：读不到 / 解析不了 = 空配置。
func Load(opts Options) *Config {
	c := &Config{opts: opts}
	c.home = opts.Home
	if c.home == "" {
		c.home = c.Env("HOME")
	}
	if c.home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			c.home = h
		}
	}
	c.data, c.file = c.loadFile()
	return c
}

// Default 是生产入口：读真实环境与配置文件。
func Default() *Config { return Load(Options{}) }

func (c *Config) loadFile() (map[string]any, string) {
	var cands []string
	if p := c.Env("HARNESS_HOOKS_CONFIG"); p != "" {
		cands = []string{p} // 显式指定 → 只用它，读不到 = 空配置
	} else {
		if hh := c.HarnessHome(); hh != "" {
			cands = append(cands, filepath.Join(hh, "config.json"))
		}
		cands = append(cands, filepath.Join(c.home, ".claude", "hooks-config.json"))
	}
	for _, f := range cands {
		f = c.Expand(f)
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m == nil {
			continue // 解析失败 → 下一个候选；显式指定时只有一个候选 = 空配置
		}
		return m, f
	}
	return map[string]any{}, ""
}

// override 取调用点给的覆盖环境变量：名字不以 HARNESS_ 开头 → 一律不读。
func (c *Config) override(env string) string {
	if !strings.HasPrefix(env, "HARNESS_") {
		return ""
	}
	return c.Env(env)
}

// Env 取环境变量（尊重 Options.Env 注入）。钩子 / 门 / 工具一律用它，不许直接 os.Getenv。
func (c *Config) Env(name string) string {
	if c.opts.Env != nil {
		return c.opts.Env[name]
	}
	return os.Getenv(name)
}

// Environ 返回 KEY=VAL 形式的环境（给子进程用；注入 Env 时只含注入的那些）。
func (c *Config) Environ() []string {
	if c.opts.Env == nil {
		return os.Environ()
	}
	keys := make([]string, 0, len(c.opts.Env))
	for k := range c.opts.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+c.opts.Env[k])
	}
	return out
}

// Home 是用户主目录。
func (c *Config) Home() string { return c.home }

// HarnessHome 是本仓根：环境变量 HARNESS_HOME（install 会写进 settings.json 的 env）。空 = 未知。
func (c *Config) HarnessHome() string { return c.Env("HARNESS_HOME") }

// Runner 是外部命令执行器。
func (c *Config) Runner() sysexec.Runner {
	if c.opts.Runner != nil {
		return c.opts.Runner
	}
	return sysexec.OS{}
}

// Transport 是 HTTP 外发的底层传输（每次调用现取，便于测试替换 http.DefaultTransport 兜底拦截）。
func (c *Config) Transport() http.RoundTripper {
	if c.opts.Transport != nil {
		return c.opts.Transport
	}
	return http.DefaultTransport
}

// Now 是当前时间。
func (c *Config) Now() time.Time {
	if c.opts.Now != nil {
		return c.opts.Now()
	}
	return time.Now()
}

var (
	harnessHomeRe = regexp.MustCompile(`\$HARNESS_HOME\b|\$\{HARNESS_HOME\}`)
	homeRe        = regexp.MustCompile(`\$HOME\b|\$\{HOME\}`)
)

// Expand 展开 `~`、`~/`、`$HARNESS_HOME`、`$HOME`。HARNESS_HOME 未设时原样保留（路径自然不存在 = 能力关闭）。
func (c *Config) Expand(p string) string {
	s := p
	if s == "~" {
		s = c.home
	} else if strings.HasPrefix(s, "~/") {
		s = filepath.Join(c.home, s[2:])
	}
	if hh := c.HarnessHome(); hh != "" {
		s = harnessHomeRe.ReplaceAllLiteralString(s, hh)
	}
	return homeRe.ReplaceAllLiteralString(s, c.home)
}

// Raw 取配置文件里的原始值（不看环境变量）。
func (c *Config) Raw(key string) (any, bool) {
	v, ok := c.data[key]
	return v, ok
}

// String 取字符串键：env 非空优先；配置里类型不对 → 默认值。
func (c *Config) String(key, def, env string) string {
	if v := c.override(env); v != "" {
		return v
	}
	if s, ok := c.data[key].(string); ok {
		return s
	}
	return def
}

// StringList 取字符串列表：env 非空时按逗号切；配置里只收字符串元素。
func (c *Config) StringList(key string, def []string, env string) []string {
	if v := c.override(env); v != "" {
		return splitComma(v)
	}
	arr, ok := c.data[key].([]any)
	if !ok {
		return def
	}
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Bool 取布尔键（只认配置文件里的 true/false；env 给了则 "1"/"true" 为真）。
func (c *Config) Bool(key string, def bool, env string) bool {
	if v := c.override(env); v != "" {
		return v == "1" || strings.EqualFold(v, "true")
	}
	if b, ok := c.data[key].(bool); ok {
		return b
	}
	return def
}

// Path 取路径键并展开。
func (c *Config) Path(key, def, env string) string { return c.Expand(c.String(key, def, env)) }

// PathList 取路径列表并逐个展开。
func (c *Config) PathList(key string, def []string, env string) []string {
	in := c.StringList(key, def, env)
	out := make([]string, 0, len(in))
	for _, p := range in {
		out = append(out, c.Expand(p))
	}
	return out
}

func splitComma(v string) []string {
	out := []string{}
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// Enabled 判钩子是否启用。默认**全部关闭**。
//   - 环境变量 HARNESS_HOOKS_ENABLE=<name>,<name> 或 all（非空即优先于配置文件）
//   - 配置 "enabled": {"<name>": true}，"*": true 全开，单个写 false 再关掉
func (c *Config) Enabled(name string) bool {
	if env := c.Env("HARNESS_HOOKS_ENABLE"); env != "" {
		for _, x := range splitComma(env) {
			if x == "all" || x == name {
				return true
			}
		}
		return false
	}
	e, ok := c.data["enabled"].(map[string]any)
	if !ok {
		return false
	}
	if v, ok := e[name].(bool); ok {
		return v
	}
	all, _ := e["*"].(bool)
	return all
}

// StateBase 是状态目录根（$HARNESS_STATE_DIR 或配置 stateDir）。空 = 未配置。
func (c *Config) StateBase() string { return c.Path("stateDir", "", "HARNESS_STATE_DIR") }

// StateDir 是某个钩子 / 工具的状态子目录。没配 stateDir → ok=false：带状态的钩子不生效（放行）。
func (c *Config) StateDir(name string) (string, bool) {
	base := c.StateBase()
	if base == "" {
		return "", false
	}
	return filepath.Join(base, name), true
}

// SessionLogDir 是本机 agent 会话记录目录（jsonl）。空 = 未配置。
func (c *Config) SessionLogDir() string {
	return c.Path("sessionLogDir", "", "HARNESS_SESSION_LOG_DIR")
}
