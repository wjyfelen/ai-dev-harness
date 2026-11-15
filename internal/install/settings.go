package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// readSettings 读 settings.json：不存在 = 空对象；存在但读不了 / 不是 JSON 对象 → error（调用方中止）。
func readSettings(p string) (*object, error) {
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return newObject(), nil
	}
	if err != nil {
		return nil, err
	}
	return parseObject(raw)
}

// validate 检查本次要动的那几个值的类型：类型不对就中止，绝不静默覆盖成我们想要的形状。
func validate(cfg *object) error {
	if v, ok := cfg.get("hooks"); ok {
		h, isObj := v.(*object)
		if !isObj {
			return errors.New(`"hooks" 不是对象`)
		}
		for _, ev := range h.keys {
			if _, isArr := h.vals[ev].([]any); !isArr {
				return fmt.Errorf(`"hooks.%s" 不是数组`, ev)
			}
		}
	}
	if v, ok := cfg.get("env"); ok {
		e, isObj := v.(*object)
		if !isObj {
			return errors.New(`"env" 不是对象`)
		}
		if hh, ok := e.get("HARNESS_HOME"); ok {
			if _, isStr := hh.(string); !isStr {
				return errors.New(`"env.HARNESS_HOME" 不是字符串`)
			}
		}
	}
	return nil
}

// cmdOf 是一条钩子在 settings.json 里的命令。
func (o Options) cmdOf(name string) string { return strconv.Quote(o.Bin) + " hook " + name }

// splitCmd 按 shell 的简单规则切词：空白分隔，支持双引号（含 \ 转义）与单引号；引号没闭合返回 nil。
func splitCmd(s string) []string {
	var sp splitter
	for i := 0; i < len(s); i++ {
		sp.feed(s[i])
	}
	return sp.done()
}

// splitter 是 splitCmd 的状态机。
type splitter struct {
	out   []string
	cur   strings.Builder
	in    bool // 当前在一个词里（含空串 ""）
	quote byte
	esc   bool
}

func (sp *splitter) feed(ch byte) {
	if sp.quote != 0 {
		sp.feedQuoted(ch)
		return
	}
	switch ch {
	case '"', '\'':
		sp.quote, sp.in = ch, true
	case ' ', '\t':
		sp.flush()
	default:
		sp.cur.WriteByte(ch)
		sp.in = true
	}
}

func (sp *splitter) feedQuoted(ch byte) {
	switch {
	case sp.esc:
		sp.cur.WriteByte(ch)
		sp.esc = false
	case sp.quote == '"' && ch == '\\':
		sp.esc = true
	case ch == sp.quote:
		sp.quote = 0
	default:
		sp.cur.WriteByte(ch)
	}
}

func (sp *splitter) flush() {
	if sp.in {
		sp.out = append(sp.out, sp.cur.String())
		sp.cur.Reset()
		sp.in = false
	}
}

func (sp *splitter) done() []string {
	if sp.quote != 0 || sp.esc {
		return nil
	}
	sp.flush()
	return sp.out
}

// entry 判一条命令是不是本工具注册的钩子，只看切词后的**可执行参数**，不在整条命令里找子串
// （用户自己的 `node ~/.claude/hooks/x.js` 之类永远不是本工具的）：
//   - 可执行参数就是本次的二进制、整条形如 `<二进制> hook <名>` → 是（名字不再注册的也算，会被清掉）；
//   - 可执行参数是别的路径上的 harness（基名为 `harness` 或与本次二进制同名）→ 只有 `<名>` 是已注册钩子名时才算
//     （二进制换了位置后的旧条目）。
//
// 返回钩子名，以及它是不是指向本次的二进制且命令写法一致（current）。
func (o Options) entry(cmd string) (name string, current bool) {
	t := splitCmd(cmd)
	if len(t) != 3 || t[1] != "hook" || t[2] == "" {
		return "", false
	}
	if t[0] != o.Bin {
		base := filepath.Base(t[0])
		if (base != "harness" && base != filepath.Base(o.Bin)) || !o.known()[t[2]] {
			return "", false
		}
	}
	return t[2], cmd == o.cmdOf(t[2])
}

// known 是注册表里的全部钩子名（已实现 + 占位）。
func (o Options) known() map[string]bool {
	m := map[string]bool{}
	for _, w := range o.Wants {
		m[w.Name] = true
	}
	for _, n := range o.Skipped {
		m[n] = true
	}
	return m
}

func key(ev, matcher, name string) string { return ev + "\x00" + matcher + "\x00" + name }

// mergeResult 是一次合并的计数。
type mergeResult struct {
	added, pruned int
	envMiss       bool
}

func (r mergeResult) changed() bool { return r.added+r.pruned > 0 || r.envMiss }

// merge 把 Wants 合并进 cfg（就地修改）：先清掉本工具的陈旧 / 重复条目，再补缺的；最后写 env.HARNESS_HOME。
// 调用前必须先过 validate。
func (o Options) merge(cfg *object) mergeResult {
	hooksObj := asObject(cfg, "hooks")
	want := map[string]bool{}
	for _, w := range o.Wants {
		want[key(w.Event, w.Matcher, w.Name)] = true
	}
	var r mergeResult
	seen := map[string]bool{}
	for _, ev := range append([]string(nil), hooksObj.keys...) {
		groups, _ := hooksObj.vals[ev].([]any)
		kept, n := o.prune(ev, groups, want, seen)
		r.pruned += n
		hooksObj.set(ev, kept)
	}
	for _, w := range o.Wants {
		if o.addWant(hooksObj, w) {
			r.added++
		}
	}
	env := asObject(cfg, "env")
	cur, _ := env.get("HARNESS_HOME")
	r.envMiss = cur != o.Home
	env.set("HARNESS_HOME", o.Home)
	return r
}

func asObject(parent *object, k string) *object {
	if v, ok := parent.get(k); ok {
		if o, ok := v.(*object); ok {
			return o
		}
	}
	o := newObject()
	parent.set(k, o)
	return o
}

func matcherOf(g *object) string {
	m, _ := g.vals["matcher"].(string)
	return m
}

func hookList(g *object) []any {
	l, _ := g.vals["hooks"].([]any)
	return l
}

func commandOf(h any) string {
	if ho, ok := h.(*object); ok {
		c, _ := ho.vals["command"].(string)
		return c
	}
	return ""
}

// stale 判一条本工具的条目该不该清：指向别的二进制路径、声明里已没有、或同一 事件+matcher+名字 已有一条。
func stale(name string, current bool, k string, want, seen map[string]bool) bool {
	if !current || !want[k] || seen[k] {
		return true
	}
	seen[k] = true
	return false
}

// prune 清掉一个事件下本工具的陈旧条目；清空了的分组整组去掉。
func (o Options) prune(ev string, groups []any, want, seen map[string]bool) ([]any, int) {
	kept := []any{}
	n := 0
	for _, gv := range groups {
		g, ok := gv.(*object)
		if !ok {
			kept = append(kept, gv)
			continue
		}
		var hs []any
		for _, h := range hookList(g) {
			if name, cur := o.entry(commandOf(h)); name != "" && stale(name, cur, key(ev, matcherOf(g), name), want, seen) {
				n++
				continue
			}
			hs = append(hs, h)
		}
		if len(hs) > 0 {
			g.set("hooks", hs)
			kept = append(kept, g)
		} else if len(hookList(g)) == 0 {
			kept = append(kept, g) // 原本就没有 hooks 的分组不是本工具的，原样保留
		}
	}
	return kept, n
}

// addWant 补一条缺的注册；已有（指向本次二进制）则返回 false。
func (o Options) addWant(hooksObj *object, w Want) bool {
	groups, _ := hooksObj.vals[w.Event].([]any)
	var target *object
	for _, gv := range groups {
		g, ok := gv.(*object)
		if !ok || matcherOf(g) != w.Matcher {
			continue
		}
		for _, h := range hookList(g) {
			if name, cur := o.entry(commandOf(h)); name == w.Name && cur {
				return false
			}
		}
		if target == nil {
			target = g
		}
	}
	e := newObject()
	e.set("type", "command")
	e.set("command", o.cmdOf(w.Name))
	if target != nil {
		target.set("hooks", append(hookList(target), e))
	} else {
		g := newObject()
		if w.Matcher != "" {
			g.set("matcher", w.Matcher)
		}
		g.set("hooks", []any{e})
		hooksObj.set(w.Event, append(groups, g))
	}
	return true
}

// planHooks 是步骤 ② 的计划：在内存里合并、打印计数，不写文件。返回缺项数（--check）与合并结果。
func planHooks(o Options, cfg *object, settings string) (int, mergeResult) {
	step(o.Out, "2/3 钩子注册（"+settings+"）")
	if len(o.Skipped) > 0 {
		fmt.Fprintf(o.Out, "  ⏭ %d 个钩子未实现，不注册：%s\n", len(o.Skipped), strings.Join(o.Skipped, " "))
	}
	r := o.merge(cfg)
	verb := map[bool][2]string{true: {"新增", "清掉"}, false: {"待新增", "待清掉"}}[o.Mode == Apply]
	envState := "已就位"
	if r.envMiss {
		envState = map[bool]string{true: "已写入", false: "缺"}[o.Mode == Apply]
	}
	fmt.Fprintf(o.Out, "  声明 %d 条；%s %d 条，%s陈旧 / 重复条目 %d 条；HARNESS_HOME env %s\n",
		len(o.Wants), verb[0], r.added, verb[1], r.pruned, envState)
	if o.Mode == Check && r.changed() {
		bad(o.Out, "钩子注册与声明不一致（--check）")
		return 1, r
	}
	return 0, r
}

// countMine 数指向本次二进制的条目。
func (o Options) countMine(hooksObj *object) int {
	got := 0
	for _, ev := range hooksObj.keys {
		groups, _ := hooksObj.vals[ev].([]any)
		for _, gv := range groups {
			g, ok := gv.(*object)
			if !ok {
				continue
			}
			for _, h := range hookList(g) {
				if n, cur := o.entry(commandOf(h)); n != "" && cur {
					got++
				}
			}
		}
	}
	return got
}

// readBack 不看「写没写成功」，看解析得出几条指向本二进制、二进制能不能执行。
func (o Options) readBack(settings string) int {
	cfg, err := readSettings(settings)
	if err != nil {
		bad(o.Out, "回读解析失败："+err.Error())
		return 1
	}
	got := o.countMine(asObject(cfg, "hooks"))
	miss := 0
	if got == len(o.Wants) {
		ok(o.Out, "回读："+strconv.Itoa(got)+" 条指向 "+o.Bin+"，与声明数一致")
	} else {
		bad(o.Out, "回读："+strconv.Itoa(got)+" 条，声明 "+strconv.Itoa(len(o.Wants))+" 条")
		miss++
	}
	if st, err := os.Stat(o.Bin); err != nil || st.Mode()&0o111 == 0 {
		bad(o.Out, o.Bin+" 不存在或不可执行 —— 注册了也跑不起来")
		miss++
	}
	return miss
}
