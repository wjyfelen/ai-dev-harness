package config

import (
	"regexp"
	"strings"
)

// 🔴 Go 的 regexp 是 RE2：**不支持** lookahead / lookbehind（`(?=` `(?!` `(?<=` `(?<!`）与反向引用。
// 配置里写了这类正则 → 编译失败 → 按「没配」处理（默认值 / 能力关闭），不会 panic。
// 需要断言语义时改成显式代码判断，见 docs/dev/porting.md §5。

// compileFlags 把 flags 字符串（i / m / s；g / u / y 忽略）转成 RE2 前缀。
func compileFlags(src, flags string) (*regexp.Regexp, error) {
	pre := ""
	for _, f := range "ims" {
		if strings.ContainsRune(flags, f) {
			pre += string(f)
		}
	}
	if pre != "" {
		src = "(?" + pre + ")" + src
	}
	return regexp.Compile(src)
}

// Regex 取一个正则：配置字符串（或 env）编译成功 → 它；取不到 / 编译失败 → def。
func (c *Config) Regex(key string, def *regexp.Regexp, env, flags string) *regexp.Regexp {
	v := c.String(key, "", env)
	if v == "" {
		return def
	}
	re, err := compileFlags(v, flags)
	if err != nil {
		return def
	}
	return re
}

// NeedRegex 取一个「必须配置」的正则：没配或编译失败 → ok=false，调用方零输出放行。
// 用于识别「测试 / lint / 查证 / 部署 / reviewer」这类团队相关的命令形态。
func (c *Config) NeedRegex(key, env, flags string) (*regexp.Regexp, bool) {
	re := c.Regex(key, nil, env, flags)
	return re, re != nil
}

// RegexList 是内置默认 + 配置里追加的正则（字符串数组，编译失败的条目跳过）。
func (c *Config) RegexList(key string, defaults []*regexp.Regexp, env, flags string) []*regexp.Regexp {
	out := append([]*regexp.Regexp{}, defaults...)
	for _, s := range c.StringList(key, nil, env) {
		if s == "" {
			continue
		}
		if re, err := compileFlags(s, flags); err == nil {
			out = append(out, re)
		}
	}
	return out
}
