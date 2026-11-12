package install

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type env struct {
	home, cdir, bin string
	opts            Options
}

func setup(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{home: filepath.Join(root, "repo"), cdir: filepath.Join(root, "claude"), bin: filepath.Join(root, "bin", "harness")}
	for p, body := range map[string]string{
		filepath.Join(e.home, "rules", "always-on.md"):    "# rules\n",
		filepath.Join(e.home, "skills", "s1", "SKILL.md"): "---\nname: s1\n---\n",
		e.bin: "x", // 假二进制：只需存在且可执行位在，从不执行
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	n := int64(1_700_000_000)
	e.opts = Options{Home: e.home, ClaudeDir: e.cdir, Bin: e.bin, Out: &bytes.Buffer{},
		Wants: []Want{{"PreToolUse", "Bash", "exit-code-pipe-guard"}, {"PostToolUse", "Bash", "pipeline-green-guard"},
			{"Stop", "", "pipeline-green-guard"}},
		Now: func() time.Time { n++; return time.Unix(n, 0) }}
	return e
}

func (e *env) run(m Mode) int {
	o := e.opts
	o.Mode = m
	return Run(o)
}

func read(t *testing.T, p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

func backups(t *testing.T, dir, base string) int {
	m, _ := filepath.Glob(filepath.Join(dir, base+".bak.*"))
	return len(m)
}

// 安装生命周期：预演 / 安装 / 体检 / 幂等。
func TestInstallLifecycle(t *testing.T) {
	e := setup(t)
	settings := filepath.Join(e.cdir, "settings.json")
	md := filepath.Join(e.cdir, "CLAUDE.md")
	moved := strconv.Quote("/old/place/harness") + " hook exit-code-pipe-guard"
	seed := `{"model":"x","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"node /other/guard.js 2>/dev/null"}]},` +
		`{"matcher":"NoSuchMatcher","hooks":[{"type":"command","command":` + strconv.Quote(moved) + `}]}]},"zeta":1.50}`
	_ = os.MkdirAll(e.cdir, 0o700)
	_ = os.WriteFile(settings, []byte(seed), 0o600)
	_ = os.WriteFile(md, []byte("# 用户自己的内容\n"), 0o600)

	// @positive-control: 装之前 --check 必须报缺项；第一遍安装后缺项从有变无、第二遍不新增
	preCheck := e.run(Check)
	e.run(Dry)
	dryClean := read(t, settings) == seed && read(t, md) == "# 用户自己的内容\n" &&
		backups(t, e.cdir, "settings.json") == 0 && !exists(filepath.Join(e.cdir, "skills"))
	first := e.run(Apply)
	bak := backups(t, e.cdir, "settings.json") == 1 && backups(t, e.cdir, "CLAUDE.md") == 1
	postCheck := e.run(Check)
	s1, m1 := read(t, settings), read(t, md)
	e.run(Apply)
	checkAll(t, []expect{
		{"装之前 --check 报缺项", preCheck > 0},
		{"默认（不带 --apply）不写任何文件", dryClean},
		{"第一遍安装无缺项", first == 0},
		{"写 settings.json / CLAUDE.md 之前留了备份", bak},
		{"装之后 --check 干净", postCheck == 0},
		{"第二遍不改 settings.json（幂等）", read(t, settings) == s1},
		{"第二遍不重复加指针行（幂等）", read(t, md) == m1},
	})
	assertSettings(t, e, read(t, settings))
	checkAll(t, []expect{
		{"CLAUDE.md 原内容保留", strings.Contains(read(t, md), "# 用户自己的内容")},
		{"指针行只有一条", strings.Count(read(t, md), "@"+filepath.Join(e.home, "rules", "always-on.md")) == 1},
		{"skill 软链指向本仓", sameDir(filepath.Join(e.cdir, "skills", "s1"), filepath.Join(e.home, "skills", "s1"))},
	})
}

type expect struct {
	name string
	ok   bool
}

func checkAll(t *testing.T, es []expect) {
	t.Helper()
	for _, e := range es {
		if !e.ok {
			t.Error(e.name)
		}
	}
}

func assertSettings(t *testing.T, e *env, got string) {
	t.Helper()
	q := strconv.Quote(e.bin)
	checkAll(t, []expect{
		{"别人的钩子原样保留（且 > 不被转义）", strings.Contains(got, "node /other/guard.js 2>/dev/null")},
		{"二进制换位置后的旧条目被清掉", !strings.Contains(got, "NoSuchMatcher") && !strings.Contains(got, "/old/place/harness")},
		{"别的键原样保留", strings.Contains(got, `"model": "x"`)},
		{"数字原样", strings.Contains(got, `"zeta": 1.50`)},
		{"注册命令指向本二进制", strings.Contains(got, q[1:len(q)-1]+`\" hook exit-code-pipe-guard`)},
		{"写入 HARNESS_HOME", strings.Contains(got, `"HARNESS_HOME": `+strconv.Quote(e.home))},
		{"键序保留", strings.Index(got, `"model"`) < strings.Index(got, `"hooks"`) && strings.Index(got, `"hooks"`) < strings.Index(got, `"zeta"`)},
	})
}

func TestBrokenSettingsAborts(t *testing.T) {
	e := setup(t)
	settings := filepath.Join(e.cdir, "settings.json")
	_ = os.MkdirAll(e.cdir, 0o700)
	for _, body := range []string{"{ \"model\": \"x\", broken\n", "[1,2]", "{} trailing"} {
		_ = os.WriteFile(settings, []byte(body), 0o600)
		// @positive-control: 坏 settings.json + --apply → 中止、文件逐字节不变、CLAUDE.md 不被创建
		if n := e.run(Apply); n != Aborted {
			t.Fatalf("%q：应中止（%d），得 %d", body, Aborted, n)
		}
		ents, _ := os.ReadDir(e.cdir)
		if read(t, settings) != body || len(ents) != 1 {
			t.Fatalf("%q：坏 settings.json 时一个文件都不许写，目录里有 %d 项", body, len(ents))
		}
	}
}

func TestMatcherChangePrunesOld(t *testing.T) {
	e := setup(t)
	if e.run(Apply) != 0 {
		t.Fatal("首装失败")
	}
	e.opts.Wants = []Want{{"PreToolUse", "Bash|Edit", "exit-code-pipe-guard"}}
	if e.run(Apply) != 0 {
		t.Fatal("改声明后重装失败")
	}
	got := read(t, filepath.Join(e.cdir, "settings.json"))
	if strings.Count(got, "hook exit-code-pipe-guard") != 1 || !strings.Contains(got, `"Bash|Edit"`) || strings.Contains(got, "pipeline-green-guard") {
		t.Fatalf("声明改了，旧条目必须清掉、不许新旧并存：\n%s", got)
	}
}

func TestSkillConflictNotOverwritten(t *testing.T) {
	e := setup(t)
	link := filepath.Join(e.cdir, "skills", "s1")
	_ = os.MkdirAll(link, 0o700)
	if n := e.run(Apply); n != 1 {
		t.Fatalf("同名的别的东西不覆盖、记一处缺项，得 %d", n)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("不许覆盖已有目录")
	}
}

func TestOrderedJSONRoundTrip(t *testing.T) {
	in := `{"b":1,"a":[true,null,"x<y"],"c":{"z":{},"y":[]}}`
	o, err := parseObject([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": 1,\n  \"a\": [\n    true,\n    null,\n    \"x<y\"\n  ],\n  \"c\": {\n    \"z\": {},\n    \"y\": []\n  }\n}\n"
	if got := string(marshal(o)); got != want {
		t.Fatalf("保序输出：\n%s", got)
	}
	o.del("a")
	if strings.Contains(string(marshal(o)), `"a"`) {
		t.Fatal("del")
	}
	if o, err := parseObject([]byte("  ")); err != nil || len(o.keys) != 0 {
		t.Fatal("空白内容 = 空对象")
	}
}

// --home 指到 ~/.claude 这类目录时，用户自己的 node 钩子（路径恰好在 <home>/hooks/ 下）绝不能被当成本工具的删掉。
func TestUserNodeHookUnderHomeKept(t *testing.T) {
	e := setup(t)
	e.opts.Home = e.cdir // 模拟 --home ~/.claude
	settings := filepath.Join(e.cdir, "settings.json")
	user := "node " + filepath.Join(e.cdir, "hooks", "x.js")
	quoted := `node "` + filepath.Join(e.cdir, "hooks", "y.js") + `"`
	seed := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":` + strconv.Quote(user) +
		`},{"type":"command","command":` + strconv.Quote(quoted) + `}]}]}}`
	_ = os.MkdirAll(e.cdir, 0o700)
	_ = os.WriteFile(settings, []byte(seed), 0o600)
	e.run(Apply)
	got := read(t, settings)
	// @positive-control: 两条用户钩子都必须原样还在；少一条就是识别又退回了子串匹配
	if !strings.Contains(got, strconv.Quote(user)[1:len(strconv.Quote(user))-1]) || !strings.Contains(got, "y.js") {
		t.Fatalf("用户自己的 node 钩子被删了：\n%s", got)
	}
}

// 二进制换了位置：旧路径条目清掉、同一钩子只留一条指向新路径；重复条目去重；未注册的名字、别的程序不动。
func TestMovedBinaryDedup(t *testing.T) {
	e := setup(t)
	settings := filepath.Join(e.cdir, "settings.json")
	cur := e.opts.cmdOf("exit-code-pipe-guard")
	old := strconv.Quote("/opt/old/harness") + " hook exit-code-pipe-guard"
	foreign := strconv.Quote("/opt/old/harness") + " hook not-a-registered-hook"
	other := "/usr/bin/other hook exit-code-pipe-guard"
	cmds := []string{old, cur, cur, foreign, other}
	var hs []string
	for _, c := range cmds {
		hs = append(hs, `{"type":"command","command":`+strconv.Quote(c)+`}`)
	}
	_ = os.MkdirAll(e.cdir, 0o700)
	_ = os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[`+strings.Join(hs, ",")+`]}]}}`), 0o600)
	pre := e.run(Check)
	e.run(Apply)
	got := read(t, settings)
	post := e.run(Check)
	checkAll(t, []expect{
		// @positive-control: 旧路径条目在 --check 下必须报出来，不许显示干净
		{"换路径后 --check 报不一致", pre > 0},
		{"旧路径条目清掉", !strings.Contains(got, `/opt/old/harness\" hook exit-code-pipe-guard`)},
		{"指向本二进制的只留一条", strings.Count(got, "hook exit-code-pipe-guard\"") == 2}, // 本二进制 1 条 + other 1 条
		{"未注册的名字不动", strings.Contains(got, "not-a-registered-hook")},
		{"别的程序不动", strings.Contains(got, "/usr/bin/other hook exit-code-pipe-guard")},
		{"装完 --check 干净", post == 0},
	})
}

// 值的类型不对 → 中止、一个字节都不写（不静默覆盖）。
func TestWrongTypeAborts(t *testing.T) {
	for _, body := range []string{`{"hooks":"x"}`, `{"hooks":{"PreToolUse":{}}}`, `{"env":[1]}`, `{"env":{"HARNESS_HOME":1}}`} {
		e := setup(t)
		settings := filepath.Join(e.cdir, "settings.json")
		_ = os.MkdirAll(e.cdir, 0o700)
		_ = os.WriteFile(settings, []byte(body), 0o600)
		if n := e.run(Apply); n != Aborted {
			t.Errorf("%s：应中止，得 %d", body, n)
		}
		ents, _ := os.ReadDir(e.cdir)
		if read(t, settings) != body || len(ents) != 1 {
			t.Errorf("%s：类型不对时不许写任何文件（目录里 %d 项）", body, len(ents))
		}
	}
}

// 指针行：CRLF、首尾空白、软链路径都算已有，不重复追加；同一时刻跑两次备份不互相覆盖。
func TestPointerVariantsAndBackups(t *testing.T) {
	e := setup(t)
	md := filepath.Join(e.cdir, "CLAUDE.md")
	link := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(e.home, link); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(e.cdir, 0o700)
	for _, body := range []string{
		"# x\r\n@" + filepath.Join(e.home, "rules", "always-on.md") + "\r\n",
		"  @" + filepath.Join(e.home, "rules", "always-on.md") + "  \n",
		"@" + filepath.Join(link, "rules", "always-on.md") + "\n",
	} {
		_ = os.WriteFile(md, []byte(body), 0o600)
		e.run(Apply)
		if read(t, md) != body {
			t.Errorf("已有等价指针行时不许再追加：%q → %q", body, read(t, md))
		}
	}
	fixed := time.Unix(1_700_000_000, 0)
	o := e.opts
	o.Now = func() time.Time { return fixed }
	p := filepath.Join(e.cdir, "f.json")
	_ = os.WriteFile(p, []byte("{}"), 0o600)
	e1, e2 := o.backup(p), o.backup(p)
	if e1 != nil || e2 != nil || backups(t, e.cdir, "f.json") != 2 {
		t.Errorf("同一时刻两次备份必须是两份文件，得 %d", backups(t, e.cdir, "f.json"))
	}
}
