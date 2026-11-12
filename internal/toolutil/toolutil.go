// Package toolutil 是 internal/tools/* 共用的小工具：
// 参数解析、「未配置，跳过」口径、git / sh 调用、键序固定且不转义 HTML 的 JSON 打印。
//
// 只给工具用；钩子与门不依赖它。
// 外部调用一律经 config.Runner()：git 来自 config.Cmd("git")，shell 来自 config.Cmd("sh")（没配退到 `sh`，
// 只有在调用方已经拿到一条**配置给的** shell 命令串时才会用到，见 Shell）。
package toolutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// Has 判命令行里有没有某个开关。
func Has(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// Val 取 `flag <值>`：flag 不在、或后面没值 / 值为空 → def。
func Val(args []string, flag, def string) string {
	for i, a := range args {
		if a == flag {
			if i+1 < len(args) && args[i+1] != "" {
				return args[i+1]
			}
			return def
		}
	}
	return def
}

// All 取全部 `flag <值>`（可重复的参数）。
func All(args []string, flag string) []string {
	var out []string
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}

// Skip 打印「⏭ 未配置 …，跳过」（stderr），统一口径。
func Skip(w io.Writer, what string) { fmt.Fprintf(w, "⏭ 未配置 %s，跳过\n", what) }

// RepoRoot 是本仓根：$HARNESS_HOME，没设则当前目录（Go 二进制不知道自己的源码在哪）。
func RepoRoot(c *config.Config) string {
	if h := c.HarnessHome(); h != "" {
		return h
	}
	abs, err := filepath.Abs(".")
	if err != nil {
		return "."
	}
	return abs
}

// DefaultBranch 是工具用的主干分支名：配置 → `<remote>/HEAD` → main。
func DefaultBranch(ctx context.Context, c *config.Config, repo string) string {
	return c.DefaultBranches(ctx, repo)[0]
}

// RemoteRef 是 `<gitRemote>/<defaultBranch>`；没配远端 → ""（调用方退到 HEAD）。
func RemoteRef(ctx context.Context, c *config.Config, repo string) string {
	r := c.GitRemoteOrEmpty()
	if r == "" {
		return ""
	}
	return r + "/" + DefaultBranch(ctx, c, repo)
}

// ErrNoGit 表示没配 git。
var ErrNoGit = errors.New("未配置 git（HARNESS_CMD_GIT / commands.git）")

// Git 跑 `git -C <dir> <args…>`，返回**原样** stdout（不 trim）。非零退出 / 起不来 → error。
func Git(ctx context.Context, c *config.Config, dir string, timeout time.Duration, args ...string) (string, error) {
	git, ok := c.Need("git")
	if !ok {
		return "", ErrNoGit
	}
	res, err := c.Runner().Run(ctx, sysexec.Cmd{Path: git, Args: append([]string{"-C", dir}, args...), Timeout: timeout})
	if err != nil {
		return "", err
	}
	return string(res.Stdout), nil
}

// ShellResult 是一次 `sh -c` 的结果。
type ShellResult struct {
	Code   int // 退出码；起不来 = -1
	Stdout string
	Stderr string
}

// Shell 跑一条**配置给的** shell 命令串：`sh -c <script> sh <args…>`，stdin 喂 input。
// shell 本身来自 config.Cmd("sh")，没配退到 `sh`（命令串本身就是显式配置，没有它调用方根本走不到这里）。
func Shell(ctx context.Context, c *config.Config, script string, input []byte, timeout time.Duration, args ...string) ShellResult {
	sh := c.Cmd("sh")
	if sh == "" {
		sh = "sh"
	}
	full := append([]string{"-c", script, "sh"}, args...)
	res, err := c.Runner().Run(ctx, sysexec.Cmd{Path: sh, Args: full, Stdin: input, Timeout: timeout})
	out := ShellResult{Code: res.ExitCode, Stdout: string(res.Stdout), Stderr: string(res.Stderr)}
	if err != nil && out.Code == 0 {
		out.Code = -1
	}
	return out
}

// Marshal 输出 JSON：不转义 HTML 字符；indent 为 0 时单行，否则按 indent 个空格缩进。
func Marshal(v any, indent int) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent > 0 {
		enc.SetIndent("", strings.Repeat(" ", indent))
	}
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// PrintJSON 打印 JSON（两格缩进）+ 换行。
func PrintJSON(w io.Writer, v any) { fmt.Fprintln(w, string(Marshal(v, 2))) }

// OrderedMap 是保持插入顺序的 JSON 对象（Go map 会排序，这里不排）。
type OrderedMap struct {
	Keys []string
	Vals map[string]any
}

// NewOrderedMap 建空表。
func NewOrderedMap() *OrderedMap { return &OrderedMap{Vals: map[string]any{}} }

// Set 设值（新键追加在末尾）。
func (m *OrderedMap) Set(k string, v any) {
	if _, ok := m.Vals[k]; !ok {
		m.Keys = append(m.Keys, k)
	}
	m.Vals[k] = v
}

// Get 取值。
func (m *OrderedMap) Get(k string) (any, bool) {
	v, ok := m.Vals[k]
	return v, ok
}

// MarshalJSON 按插入顺序输出。
func (m *OrderedMap) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range m.Keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(Marshal(k, 0))
		buf.WriteByte(':')
		buf.Write(Marshal(m.Vals[k], 0))
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// JSString 把 JSON 解出的值转成字符串：nil → ""、数字不带多余小数。
func JSString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return FormatNum(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return string(Marshal(v, 0))
}

// TmplString 把值嵌进模板文本：nil → "undefined"（报告里与缺值对照用）。
func TmplString(v any) string {
	if v == nil {
		return "undefined"
	}
	return JSString(v)
}

// FormatNum 打印数字，不带多余小数（12 → "12"、12.5 → "12.5"）。
func FormatNum(f float64) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// Round1 四舍五入到一位小数。
func Round1(f float64) float64 { return math.Round(f*10) / 10 }

// Truthy 判 JSON 解出的值是否为「有值」：nil / false / 0 / "" 为假。
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	case bool:
		return x
	}
	return true
}

// Clip 按字符截前 n 个（按 rune 截，不切坏中文）。
func Clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// EncodeURIComponent 是 URI 分量编码：保留 A-Za-z0-9 -_.!~*'()，其余按 UTF-8 百分号编码。
func EncodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if isUnreserved(ch) {
			b.WriteByte(ch)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", ch)
	}
	return b.String()
}

func isUnreserved(ch byte) bool {
	switch {
	case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
		return true
	}
	return strings.IndexByte("-_.!~*'()", ch) >= 0
}

// ISOTime 是 ISO 8601 时间串（UTC、毫秒）。
func ISOTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ParseTime 解析时间：认 RFC3339（含小数秒）与纯日期；认不出 → 0。返回毫秒。
func ParseTime(s string) int64 {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}
