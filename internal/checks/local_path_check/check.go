// Package local_path_check 是「写死本机路径」的门。
//
// 为什么值得进 CI（同一形状第二次 → 升级成机械门）：写死本机路径的代码在**作者这台机器上照样跑**，
// 装到别人机器上才静默失效——「本机能跑」和「对」长得一模一样。两种典型形态：
//
//	① 绝对 home 路径：`/<Users|home>/<某人>/<dir>/...` 写进脚本或文档，换台机器就指向空气。
//	② 目录名写死：代码里把「某个仓在本地的目录名」当路径用（`<dir>/<某仓>/tools/...`），
//	   作者机器上那个目录恰好存在，别人 clone 到别的目录名下就静默取不到配置。
//
// 判据（刻意窄，宁可漏报不误报——误报率一上去人就学会忽略它）：
//
//	① 内置：绝对 home 路径（用户名至少 2 个字符：单字母是钩子自检夹具的惯用占位）
//	   —— 一律该写成 `$HOME` / 用户主目录 API / 仓内相对路径 / `$HARNESS_HOME`
//	② 可选：仓根 `.local-path-deny` 每行一条正则（ERE 写法、按 RE2 编译），登记本团队
//	   「某个目录名只该出现在 clone URL、不该当本地路径用」这类形态（# 开头为注释）。
//	   🔴 写 deny 模式时只认**路径用法**（紧跟 `/子目录`、`cd` 进去），不认裸目录名。
//
// 退出码：0 = 干净；1 = 命中；2 = 工具自己坏了。
// 用法：harness check local-path-check [根目录，默认当前目录]
package local_path_check

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/textscan"
)

// Name 是门名。
const Name = "local-path-check"

// DenyFile 是扫描根下的可选 deny 模式表。
const DenyFile = ".local-path-deny"

// homeRe 是内置判据。`Users` / `home` 分开拼——本文件自己不该被自己扫中。
var homeRe = regexp.MustCompile(`/` + "Users" + `/[a-z][a-z0-9._-]+/|/` + "home" + `/[a-z][a-z0-9._-]+/`)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "写死本机路径（绝对 home 路径 + 可选 .local-path-deny）", Status: registry.Implemented, Run: run,
	})
}

// Scan 扫 root：命中行「🔴 文件:行号  [判据名]」写到 w。返回 0 无命中 / 1 有命中 / 2 坏了。
func Scan(root string, w io.Writer) int {
	files, err := textscan.Load(root, textscan.Options{
		ExcludeDirs: []string{".git", "node_modules"},
	})
	if err != nil {
		fmt.Fprintf(w, "🔴 local-path-check：grep 执行失败，结果不可信\n%v\n", err)
		return 2
	}
	var out []string
	for _, h := range textscan.Grep(files, homeRe) {
		out = append(out, fmt.Sprintf("%s:%d  [绝对 home 路径]", h.Path, h.Line))
	}
	deny, rc := denyHits(root, files, w)
	if rc == 2 {
		return 2
	}
	out = append(out, deny...)
	if len(out) == 0 {
		return 0
	}
	for _, l := range out {
		fmt.Fprintln(w, "🔴 "+l)
	}
	return 1
}

// denyHits 逐条跑 .local-path-deny（文件不存在 = 没有可选判据）。deny 表本身不扫。
func denyHits(root string, files []textscan.File, w io.Writer) ([]string, int) {
	lines, err := textscan.ReadLines(textscan.Join(root, DenyFile))
	if err != nil {
		return nil, 0
	}
	scanned := make([]textscan.File, 0, len(files))
	for _, f := range files {
		if !strings.HasSuffix("/"+f.Rel, "/"+DenyFile) {
			scanned = append(scanned, f)
		}
	}
	var out []string
	for _, src := range lines {
		if src == "" || strings.HasPrefix(src, "#") {
			continue
		}
		re, err := regexp.Compile(src)
		if err != nil {
			fmt.Fprintf(w, "🔴 local-path-check：.local-path-deny 里的模式 grep 执行失败（正则写错？），结果不可信：%s\n", src)
			return nil, 2
		}
		for _, h := range textscan.Grep(scanned, re) {
			out = append(out, fmt.Sprintf("%s:%d  [deny: %s]", h.Path, h.Line, src))
		}
	}
	return out, 0
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	var buf strings.Builder
	rc := Scan(root, &buf)
	fmt.Fprint(e.Stdout, buf.String())
	switch rc {
	case 2:
		return 2
	case 1:
		fmt.Fprintln(e.Stdout, "")
		fmt.Fprintf(e.Stdout, "🔴 local-path-check：%d 处写死了本机路径。\n", strings.Count(buf.String(), "🔴"))
		fmt.Fprintln(e.Stdout, "   改成 $HOME / os.homedir() / 仓内相对路径 / $HARNESS_HOME；")
		fmt.Fprintln(e.Stdout, "   确实是要拦的团队特有形态，写进 .local-path-deny（只认路径用法，不认裸目录名）。")
		return 1
	}
	fmt.Fprintln(e.Stdout, "✅ local-path-check：无命中（只认本地路径形态，不碰正文里的仓名说明）")
	return 0
}
