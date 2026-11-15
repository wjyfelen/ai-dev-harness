package pii_log_guard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

const goPath = "/x/internal/foo/handler.go"

func ptr(s string) *string { return &s }

// 用例表。
func TestVerdict(t *testing.T) {
	cases := []struct {
		name, path, body, base string
		want                   bool
	}{
		// @positive-control: 直接把 userEmail / phoneNumber / userIP 塞进 logger.*f 的可变参数里，必然命中；
		// 放行侧用 MaskEmail / MaskPhone / len(PII) 做对照组，保证不是「全拦」或「全放」。
		{"明文打邮箱 → 拦", goPath, `logger.Warnf("%s user %d email %s invalid", reqID, uid, userEmail)`, "", true},
		{"明文打手机号 → 拦", goPath, `logger.Infof("%s download filter, phone:%s", reqID, phoneNumber)`, "", true},
		{"明文打用户 IP → 拦", goPath, `logger.Infof("%s from %s", reqID, userIP)`, "", true},
		{"len( 与 PII 同行共现 → 仍要拦", goPath, `logger.Infof("%s email:%s len:%d", reqID, userEmail, len(list))`, "", true},
		{"同行一个字段脱敏、另一个裸打 → 仍要拦", goPath, `logger.Infof("%s ip:%s email:%s", MaskIP(ip), userEmail)`, "", true},
		{"已用 MaskEmail → 放行", goPath, `logger.Warnf("%s email %s invalid", reqID, pii.MaskEmail(userEmail))`, "", false},
		{"已用 MaskPhone → 放行", goPath, `logger.Infof("%s phone:%s", reqID, pii.MaskPhone(userMobile))`, "", false},
		{"len 包住 PII 本身 → 放行", goPath, `logger.Errorf("%s fail, email_len: %d", reqID, len(userEmail))`, "", false},
		{"哈希后打 → 放行", goPath, `logger.Infof("%s %s", reqID, md5Hex(userEmail))`, "", false},
		{"LogString 摘要 → 放行", goPath, `logger.Infof("%s profile check: %s", reqID, userInfo.LogString())`, "", false},
		{"手写掩码 → 放行", goPath, `logger.Error(reqID, "insert failed, email: ****** err:", err)`, "", false},
		{"字段名只出现在格式串里 → 放行", goPath, `logger.Warnf("%s empty userEmail", reqID)`, "", false},
		{"判空分支 → 放行", goPath, `if userEmail == "" { logger.Warnf("%s no email", reqID) }`, "", false},
		{"不是日志调用（赋值）→ 放行", goPath, `mail.To = strings.Join(toList, ";")`, "", false},
		{"整行注释 → 放行", goPath, `// 不要把 userEmail 打进 logger.Infof`, "", false},
		{"块注释续行 → 放行", goPath, ` * logger.Infof("%s", userEmail) 是反例`, "", false},
		{"行尾注释里的反例 → 放行", goPath, `doSomething() // 别在 logger.Infof( 里打 userEmail`, "", false},
		{"测试文件 → 放行", "/x/foo_test.go", `logger.Infof("%s email:%s", reqID, userEmail)`, "", false},
		{"非 go 文件 → 放行", "/x/foo.md", `logger.Infof("%s email:%s", reqID, userEmail)`, "", false},
		{"泛化词不误报（商品名）→ 放行", goPath, `logger.Infof("%s product_name:%s", reqID, productName)`, "", false},
		{"泛化词不误报（门店地址）→ 放行", goPath, `logger.Infof("%s store addr:%s", reqID, storeAddress)`, "", false},
		{"UserName 常作登录账号 → 刻意不收，放行", goPath, `logger.Infof("%s operator:%s", reqID, userName)`, "", false},
		{"多行内容里有一行命中 → 拦", goPath, "x := 1\nlogger.Infof(\"%s u:%s\", reqID, userMobile)\ny := 2", "", true},
		{"违规行在底本里已存在（存量）→ 放行", goPath, "x := 1\nlogger.Infof(\"%s u:%s\", reqID, userMobile)\ny := 2",
			`logger.Infof("%s u:%s", reqID, userMobile)`, false},
		{"底本有存量、这次又新增一条 → 拦", goPath,
			"logger.Infof(\"%s u:%s\", reqID, userMobile)\nlogger.Infof(\"%s e:%s\", reqID, userEmail)",
			`logger.Infof("%s u:%s", reqID, userMobile)`, true},
		{"【已知缺口】参数换行的跨行调用 → 当前放行", goPath, "logger.Infof(\"%s email:%s\",\n\treqID, userEmail)", "", false},
		{"【已知缺口】整包 %+v 打含 PII 的结构体 → 当前放行", goPath, `logger.Infof("%s info: %+v", reqID, fooInfo)`, "", false},
		{"空内容 → 放行", goPath, "", "", false},
		// ── 补充边界 ──
		{"反引号字符串里的字段名 → 放行", goPath, "logger.Infof(`%s userEmail`, reqID)", "", false},
		{"!= \"\" 判空 → 放行", goPath, `logger.Infof("%s", reqID, phone != "")`, "", false},
		{"glog 也认 → 拦", goPath, `glog.Errorf("x %s", idCard)`, "", true},
	}
	for _, tc := range cases {
		if got := Verdict(tc.path, tc.body, ptr(tc.base)) != nil; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func newCfg(t *testing.T, env map[string]string) *config.Config {
	full := map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent"}
	for k, v := range env {
		full[k] = v
	}
	return config.Load(config.Options{Env: full})
}

func TestRunShapes(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.go")
	stock := `logger.Infof("%s u:%s", reqID, userMobile)`
	if err := os.WriteFile(f, []byte("package a\n"+stock+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hit := `logger.Infof("%s e:%s", reqID, userEmail)`
	cases := []struct {
		name string
		in   map[string]any
		env  map[string]string
		want bool
	}{
		{"Write 新增违规 → 拦", map[string]any{"file_path": f, "content": "package a\n" + hit}, nil, true},
		{"Write 只有磁盘上的存量 → 放行", map[string]any{"file_path": f, "content": "package a\n" + stock + "\nx := 1"}, nil, false},
		{"Edit 新增违规 → 拦", map[string]any{"file_path": f, "old_string": "x", "new_string": hit}, nil, true},
		{"MultiEdit 新增违规 → 拦", map[string]any{"file_path": f, "edits": []any{map[string]any{"old_string": "a", "new_string": hit}}}, nil, true},
		{"MultiEdit 底本已有 → 放行", map[string]any{"file_path": f, "edits": []any{map[string]any{"old_string": hit, "new_string": hit}}}, nil, false},
		{"逃生门 → 放行", map[string]any{"file_path": f, "content": hit}, map[string]string{"HARNESS_SKIP_PII_LOG_GUARD": "1"}, false},
		{"无 tool_input → 放行", nil, nil, false},
	}
	for _, tc := range cases {
		p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Write", ToolInput: tc.in}
		r := run(context.Background(), p, newCfg(t, tc.env))
		if got := r.Kind == hookio.KindDeny; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %+v", tc.name, tc.want, r)
		}
	}
	p := &hookio.Payload{ToolInput: map[string]any{"file_path": f, "content": hit}}
	if r := run(context.Background(), p, newCfg(t, nil)); !strings.Contains(r.Message, "`userEmail`") || !strings.Contains(r.Message, "MaskEmail(x)") {
		t.Fatalf("文案应点名 token 并给默认脱敏提示，得 %q", r.Message)
	}
}
