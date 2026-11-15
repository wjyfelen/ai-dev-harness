// Package install 把本仓接进本机的 Claude Code。
//
// 做三件事：
//
//	① 常驻规则：在 <Claude 配置目录>/CLAUDE.md 加一行 `@<本仓>/rules/always-on.md`（原生 @ 导入，每轮注入）
//	② 钩子：按注册表里**已实现**钩子的 事件:matcher 声明，合并进 settings.json，命令是 `"<harness 二进制>" hook <名>`；
//	   同时把 HARNESS_HOME 写进 settings.json 的 env
//	③ skill：把 skills/<名>/ 软链到 <Claude 配置目录>/skills/<名>
//
// 🔴 纪律：
//
//	① 幂等 —— 重复跑不会重复注册、不会重复加指针行（指针行比较时忽略首尾空白 / CRLF，并按真实路径比）
//	② 绝不盲写 —— 先解析 settings.json 并核要动的值的类型（坏了 / 类型不对 → 整体中止、一个字节都不写，连 CLAUDE.md 也不动）；
//	   所有检查与备份做完才开始写；写是「临时文件 + rename」，中途失败不留半个文件；
//	   只动「可执行参数是 harness 二进制、且形如 `<二进制> hook <已注册名>`」的条目，其余原样保留
//	③ 默认只预演：不带 --apply 不写任何文件
//	④ 注册完 ≠ 生效 —— 结尾回读 settings.json 数条目，并核二进制可执行
//
// 同一个钩子在 settings.json 里的条目必须与它的声明一一对应：声明从 `Edit|Write` 改成 `Edit|Write|Bash`
// 时旧条目会被清掉；二进制换了位置，指向旧路径的条目也会被清掉；同一条重复出现只留一条。
// 未实现的占位钩子**不注册**：注册一个永远放行的钩子，会让人以为保护已经开着。
package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Mode 是运行模式。
type Mode int

// 运行模式：预演（默认）/ 安装 / 只体检。
const (
	Dry Mode = iota
	Apply
	Check
)

// Want 是一条要注册的钩子：事件、matcher（可空）、钩子名。
type Want struct {
	Event, Matcher, Name string
}

// Options 是一次安装的输入。
type Options struct {
	Home      string // 本仓根（HARNESS_HOME）
	ClaudeDir string // Claude 配置目录（$CLAUDE_CONFIG_DIR 或 ~/.claude）
	Bin       string // harness 二进制的绝对路径
	Mode      Mode
	Wants     []Want
	Skipped   []string // 未实现、不注册的钩子名（只用于打印）
	Out       io.Writer
	Now       func() time.Time
}

// Aborted 是 settings.json 坏了、已中止未写任何文件时的返回值。
const Aborted = 3

// Run 执行安装，返回缺项数；settings.json 坏了 / 类型不对 / 备份失败返回 Aborted。
func Run(o Options) int {
	if o.Now == nil {
		o.Now = time.Now
	}
	settings := filepath.Join(o.ClaudeDir, "settings.json")
	cfg, err := readSettings(settings)
	if err == nil {
		err = validate(cfg)
	}
	if err != nil {
		bad(o.Out, settings+" 不是可合并的 JSON 对象（"+err.Error()+"）—— 已中止，未写任何文件。修好后重跑")
		return Aborted
	}
	ptr := planPointer(o)
	hm, r := planHooks(o, cfg, settings)
	miss := ptr.miss + hm
	if o.Mode == Apply {
		m, abort := apply(o, settings, cfg, r, ptr)
		if abort {
			return Aborted
		}
		miss += m
	}
	return miss + skills(o)
}

// apply 先备份全部要改的文件（任何一个失败 → 中止、一个字节都不写），再原子写。
func apply(o Options, settings string, cfg *object, r mergeResult, ptr pointerPlan) (int, bool) {
	if err := os.MkdirAll(o.ClaudeDir, 0o755); err != nil {
		bad(o.Out, "建目录失败："+err.Error())
		return 1, true
	}
	if !o.backupAll(map[string]bool{settings: r.changed(), ptr.md: ptr.need}) {
		return 0, true
	}
	miss := 0
	if r.changed() {
		if err := writeAtomic(settings, marshal(cfg)); err != nil {
			bad(o.Out, "写 "+settings+" 失败："+err.Error())
			return 1, false
		}
	}
	miss += o.readBack(settings)
	if ptr.need {
		miss += appendPointer(o, ptr)
	}
	return miss, false
}

func ok(w io.Writer, s string)   { fmt.Fprintf(w, "  ✅ %s\n", s) }
func bad(w io.Writer, s string)  { fmt.Fprintf(w, "  🔴 %s\n", s) }
func step(w io.Writer, s string) { fmt.Fprintf(w, "\n▶ %s\n", s) }

// backupAll 备份所有「要改且已存在」的文件；任何一个失败 → false（调用方中止，不写任何文件）。
func (o Options) backupAll(changing map[string]bool) bool {
	for f, ch := range changing {
		if !ch || !exists(f) {
			continue
		}
		if err := o.backup(f); err != nil {
			bad(o.Out, "备份 "+f+" 失败（"+err.Error()+"）—— 已中止，未改任何文件")
			return false
		}
	}
	return true
}

// backup 写 <path>.bak.<纳秒>；同名已存在就加序号，绝不覆盖已有备份。
func (o Options) backup(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	base := path + ".bak." + strconv.FormatInt(o.Now().UnixNano(), 10)
	for i := 0; i < 100; i++ {
		name := base
		if i > 0 {
			name += "." + strconv.Itoa(i)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	return errors.New("备份文件名冲突过多")
}

// writeAtomic 写到同目录的临时文件再 rename；path 是软链时写到它指向的真实文件（软链保留）。
func writeAtomic(path string, data []byte) error {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	perm := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		perm = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// ── ① 常驻规则指针 ──

// pointerPlan 是步骤 ① 的计划。
type pointerPlan struct {
	md, line string
	need     bool // Apply 时要追加
	miss     int
}

// hasPointer 判 CLAUDE.md 里是否已有指向 target 的 `@` 行：比较前去掉首尾空白（含 CRLF 的 \r），
// 并按真实路径比（软链 / 相对写法指向同一个文件也算有）。
func hasPointer(path, target string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	want := realPath(target)
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "@") {
			continue
		}
		p := l[1:]
		if p == target || realPath(p) == want {
			return true
		}
	}
	return false
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func planPointer(o Options) pointerPlan {
	target := filepath.Join(o.Home, "rules", "always-on.md")
	pp := pointerPlan{md: filepath.Join(o.ClaudeDir, "CLAUDE.md"), line: "@" + target}
	step(o.Out, "1/3 常驻规则指针（"+pp.md+"）")
	switch {
	case !exists(target):
		bad(o.Out, "本仓没有 rules/always-on.md —— 指针会指向空气，跳过")
		pp.miss = 1
	case hasPointer(pp.md, target):
		ok(o.Out, "已有指针行")
	case o.Mode == Check:
		bad(o.Out, "缺指针行："+pp.line)
		pp.miss = 1
	case o.Mode == Dry:
		fmt.Fprintf(o.Out, "  [dry-run] 会在 %s 末尾追加：%s\n", pp.md, pp.line)
	default:
		pp.need = true
	}
	return pp
}

func appendPointer(o Options, pp pointerPlan) int {
	cur, err := os.ReadFile(pp.md)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		bad(o.Out, "读 "+pp.md+" 失败："+err.Error())
		return 1
	}
	body := string(cur)
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if body != "" {
		body += "\n"
	}
	if err := writeAtomic(pp.md, []byte(body+pp.line+"\n")); err != nil || !hasPointer(pp.md, strings.TrimPrefix(pp.line, "@")) {
		bad(o.Out, "追加后回读不到指针行")
		return 1
	}
	ok(o.Out, "已追加指针行")
	return 0
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ── ③ skill 软链 ──

func skills(o Options) int {
	dir := filepath.Join(o.ClaudeDir, "skills")
	step(o.Out, "3/3 skill 软链（"+dir+"）")
	srcs, _ := filepath.Glob(filepath.Join(o.Home, "skills", "*", "SKILL.md"))
	miss := 0
	for _, s := range srcs {
		miss += linkSkill(o, filepath.Dir(s), filepath.Join(dir, filepath.Base(filepath.Dir(s))))
	}
	return miss
}

func linkSkill(o Options, src, link string) int {
	name := filepath.Base(src)
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 && sameDir(link, src) {
			ok(o.Out, name+" 已链好")
			return 0
		}
		// 🔴 已有同名的别的东西（别人的 skill / 旧的实体拷贝）：不覆盖，报出来让人决定
		bad(o.Out, link+" 已存在且不指向本仓 —— 不覆盖，手工处理后重跑")
		return 1
	}
	switch o.Mode {
	case Check:
		bad(o.Out, "缺软链 "+name)
		return 1
	case Dry:
		fmt.Fprintf(o.Out, "  [dry-run] ln -s %s %s\n", src, link)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil || os.Symlink(src, link) != nil {
		bad(o.Out, name+" 链接失败")
		return 1
	}
	ok(o.Out, name+" 已链")
	return 0
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// FromRegistry 把注册表拆成要注册的（已实现）与跳过的（未实现）。
func FromRegistry(hs []registry.Hook) (wants []Want, skipped []string) {
	for _, h := range hs {
		if h.Status != registry.Implemented {
			skipped = append(skipped, h.Name)
			continue
		}
		for _, spec := range h.Events {
			ev, m, err := registry.ParseEvent(spec)
			if err == nil {
				wants = append(wants, Want{Event: ev, Matcher: m, Name: h.Name})
			}
		}
	}
	return wants, skipped
}
