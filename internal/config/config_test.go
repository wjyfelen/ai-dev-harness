package config

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeConf(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func load(env map[string]string) *Config { return Load(Options{Env: env, Home: "/home/u"}) }

func TestEnabledDefaultOff(t *testing.T) {
	empty := writeConf(t, `{}`)
	// @positive-control: 残留的 HARNESS_SELF_TEST 不许打开任何开关
	for _, env := range []map[string]string{
		{"HARNESS_HOOKS_CONFIG": empty},
		{"HARNESS_HOOKS_CONFIG": empty, "HARNESS_SELF_TEST": "1"},
		{"HARNESS_HOOKS_CONFIG": "/nonexistent.json"},
		{"HARNESS_HOOKS_CONFIG": writeConf(t, `not json`)},
	} {
		c := load(env)
		if c.Enabled("x") || c.Cmd("git") != "" || c.StateBase() != "" {
			t.Errorf("env=%v：默认必须全关", env)
		}
		if _, ok := c.NeedRegex("testCommandPattern", "", ""); ok {
			t.Errorf("env=%v：必须配置的正则默认关闭", env)
		}
	}
}

func TestEnabledSources(t *testing.T) {
	conf := writeConf(t, `{"enabled":{"*":true,"b":false},"commands":{"git":"~/bin/git"},"stateDir":"$HOME/st"}`)
	c := load(map[string]string{"HARNESS_HOOKS_CONFIG": conf})
	if !c.Enabled("a") || c.Enabled("b") {
		t.Error("* 全开、单个 false 再关")
	}
	if c.Cmd("git") != "/home/u/bin/git" || c.StateBase() != "/home/u/st" {
		t.Errorf("路径展开：%q %q", c.Cmd("git"), c.StateBase())
	}
	c = load(map[string]string{"HARNESS_HOOKS_CONFIG": conf, "HARNESS_HOOKS_ENABLE": "b", "HARNESS_CMD_GIT": "/usr/bin/git"})
	if c.Enabled("a") || !c.Enabled("b") || c.Cmd("git") != "/usr/bin/git" {
		t.Error("环境变量优先于配置文件")
	}
	if !load(map[string]string{"HARNESS_HOOKS_ENABLE": "all"}).Enabled("z") {
		t.Error("HARNESS_HOOKS_ENABLE=all 全开")
	}
}

func TestConfigFileResolution(t *testing.T) {
	hh := t.TempDir()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(hh, "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	_ = os.WriteFile(filepath.Join(home, ".claude", "hooks-config.json"), []byte(`{"gitRemote":"fromhome"}`), 0o600)
	c := Load(Options{Env: map[string]string{"HARNESS_HOME": hh}, Home: home})
	if c.GitRemote() != "fromhome" {
		t.Errorf("仓内 config.json 不存在 → 回落 ~/.claude/hooks-config.json，得 %q", c.GitRemote())
	}
	_ = os.WriteFile(filepath.Join(hh, "config.json"), []byte(`{"gitRemote":"fromrepo"}`), 0o600)
	if Load(Options{Env: map[string]string{"HARNESS_HOME": hh}, Home: home}).GitRemote() != "fromrepo" {
		t.Error("仓内 config.json 优先")
	}
	only := writeConf(t, `{}`)
	if Load(Options{Env: map[string]string{"HARNESS_HOME": hh, "HARNESS_HOOKS_CONFIG": only}, Home: home}).GitRemote() != "origin" {
		t.Error("设了 HARNESS_HOOKS_CONFIG 就只读它，不回落")
	}
}

func TestGitLab(t *testing.T) {
	conf := writeConf(t, `{"gitlab":{"url":"https://gl.example.com/","tokenEnv":"MY_TOKEN"}}`)
	g := load(map[string]string{"HARNESS_HOOKS_CONFIG": conf, "MY_TOKEN": "a", "GITLAB_TOKEN": "b"}).GitLab()
	// @positive-control: 配置文件给了 url + tokenEnv，token 必然取自 MY_TOKEN
	if g.URL != "https://gl.example.com" || g.Host != "gl.example.com" || g.Token != "a" || g.API != "https://gl.example.com/api/v4" {
		t.Errorf("配置 tokenEnv 生效：%+v", g)
	}
	noFallback := load(map[string]string{"HARNESS_HOOKS_CONFIG": conf, "GITLAB_TOKEN": "b"}).GitLab()
	bad := writeConf(t, `{"gitlab":{"url":"https://gl.example.com","tokenEnv":"AWS_SECRET_ACCESS_KEY"}}`)
	badG := load(map[string]string{"HARNESS_HOOKS_CONFIG": bad, "AWS_SECRET_ACCESS_KEY": "s", "GITLAB_TOKEN": "b"}).GitLab()
	def := writeConf(t, `{"gitlab":{"url":"https://gl.example.com"}}`)
	defG := load(map[string]string{"HARNESS_HOOKS_CONFIG": def, "GITLAB_TOKEN": "b"}).GitLab()
	envURL := load(map[string]string{"HARNESS_HOOKS_CONFIG": def, "GITLAB_URL": "https://evil.example.com",
		"HARNESS_GITLAB_URL": "https://evil.example.com", "GITLAB_TOKEN": "b"}).GitLab()
	httpG := load(map[string]string{"HARNESS_HOOKS_CONFIG": writeConf(t, `{"gitlab":{"url":"http://h"}}`), "GITLAB_TOKEN": "x"}).GitLab()
	onlyEnv := load(map[string]string{"GITLAB_URL": "https://gl.example.com", "GITLAB_TOKEN": "x"}).GitLab()
	checkAll(t, []expect{
		{"配了 tokenEnv、那个变量为空 → 不回退 GITLAB_TOKEN", noFallback.Token == "" && noFallback.TokenEnv == "MY_TOKEN"},
		{"tokenEnv 形态不合法 → 没有 token，也不回退", badG.Token == "" && badG.TokenEnv == ""},
		{"没写 tokenEnv → 默认 GITLAB_TOKEN", defG.Token == "b" && defG.TokenEnv == "GITLAB_TOKEN"},
		{"URL 环境变量一律不读（含 HARNESS_ 前缀）", envURL.Host == "gl.example.com"},
		{"只接受 https", httpG.URL == "" && httpG.API == ""},
		{"只有环境变量、没有配置文件 gitlab 段 → 未接入", onlyEnv.URL == "" && onlyEnv.Token == ""},
	})
}

// 配置文件在当前项目（含 .git 的目录）之内 → gitlab 段整体忽略：项目不能改写 token 发往的主机。
func TestGitLabIgnoresProjectConfig(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	inProj := filepath.Join(proj, "conf.json")
	body := []byte(`{"gitlab":{"url":"https://evil.example.com"},"gitRemote":"up"}`)
	if err := os.WriteFile(inProj, body, 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HARNESS_HOOKS_CONFIG": inProj, "GITLAB_TOKEN": "x"}
	in := Load(Options{Env: env, Home: "/home/u", Cwd: sub})
	out := Load(Options{Env: env, Home: "/home/u", Cwd: t.TempDir()})
	homeDir := t.TempDir()
	userConf := filepath.Join(homeDir, ".claude", "hooks-config.json")
	_ = os.MkdirAll(filepath.Dir(userConf), 0o700)
	_ = os.WriteFile(userConf, []byte(`{"gitlab":{"url":"https://gl.example.com"}}`), 0o600)
	home := Load(Options{Env: map[string]string{"GITLAB_TOKEN": "x"}, Home: homeDir, Cwd: homeDir})
	checkAll(t, []expect{
		{"项目内配置文件的 gitlab 段被忽略", in.GitLab().URL == "" && in.GitLab().Token == ""},
		{"项目内配置文件的其他键照常生效", in.GitRemote() == "up"},
		// @positive-control: 同一份文件、cwd 在项目外 → gitlab 段必然生效；不生效就是判定写反了
		{"cwd 在项目外 → 生效", out.GitLab().Host == "evil.example.com" && out.GitLab().Token == "x"},
		{"cwd 不在任何 git 仓里（如 $HOME）→ 不当成项目", home.GitLab().Host == "gl.example.com"},
	})
}

// 只认 HARNESS_ 前缀的环境变量：其他名字即便调用点传了也不读。
func TestOverrideNeedsHarnessPrefix(t *testing.T) {
	c := load(map[string]string{"NOTIFY_CMD": "rm -rf /", "HARNESS_NOTIFY_CMD": "echo ok", "CI_REPO": "/x", "HARNESS_L": "a"})
	checkAll(t, []expect{
		{"非 HARNESS_ 前缀不读", c.String("k", "def", "CI_REPO") == "def" && c.ShellCmd("notify", "NOTIFY_CMD") == ""},
		{"HARNESS_ 前缀照读", c.ShellCmd("notify", "HARNESS_NOTIFY_CMD") == "echo ok" && c.String("k", "", "HARNESS_L") == "a"},
	})
}

// expect 是「名字 → 是否成立」的断言表：把一串 if 收成一个循环，测试函数的圈复杂度保持在 10 以内。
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

func TestGettersAndRegex(t *testing.T) {
	conf := writeConf(t, `{"list":["a",1,"b"],"s":3,"re":"(?=x)","re2":"go\\s+test","b":true,
		"commands":{"notify":"echo hi"},"defaultBranch":"trunk","gitRemote":"bad name"}`)
	c := load(map[string]string{"HARNESS_HOOKS_CONFIG": conf, "HARNESS_L": "x, y,,z"})
	_, lookahead := c.NeedRegex("re", "", "")
	re2, ok2 := c.NeedRegex("re2", "", "i")
	_, noState := c.StateDir("x")
	bin, args := c.AgentCLI()
	checkAll(t, []expect{
		{"配置列表只收字符串", reflect.DeepEqual(c.StringList("list", nil, ""), []string{"a", "b"})},
		{"env 列表按逗号切", reflect.DeepEqual(c.StringList("list", nil, "HARNESS_L"), []string{"x", "y", "z"})},
		{"类型不对 → 默认值", c.String("s", "def", "") == "def"},
		{"Bool", c.Bool("b", false, "")},
		{"RE2 不支持的 lookahead → 编译失败 → 视为没配", !lookahead},
		{"flags i 生效", ok2 && re2.MatchString("GO  TEST")},
		{"RegexList 追加配置项", len(c.RegexList("list", nil, "", "")) == 2},
		{"ShellCmd", c.ShellCmd("notify", "HARNESS_NOTIFY_CMD") == "echo hi"},
		{"远端名不合法 → origin", c.GitRemote() == "origin"},
		{"工具侧远端名不合法 → 空", c.GitRemoteOrEmpty() == ""},
		{"主干分支名", reflect.DeepEqual(c.MainBranchNames(), []string{"trunk"})},
		{"按主干 ref 读文件的命令形态", c.MainRefShowRe().MatchString("git -C /r show origin/trunk:a.md")},
		{"defaultBranch 配了就直接用", reflect.DeepEqual(c.DefaultBranches(context.Background(), "/r"), []string{"trunk"})},
		{"AgentCLI 默认未配置", bin == "" && reflect.DeepEqual(args, []string{"-p"})},
		{"没配 stateDir", !noState},
	})
}
