// Package pii_log_guard 是「个人信息不许写进日志」的机械判据。
//
// 事件：PreToolUse:Edit|Write。命中即 deny（写进去就等于泄漏，拦在落盘前）。
//
// 🔴 判据只做一档：单行、形态①——日志调用同一行里，某个 PII 字段名**以裸值形式**被传进去。
// 不覆盖（已知缺口，故意的）：参数换行的跨行调用；整包 `%+v` / Marshal 含 PII 字段的结构体
// （方法见 docs/security/pii-in-logs.md）。🔴 门放行 ≠ 合规：门只认固定字段名清单，必然是真子集。
//
// 两条降误报的关键处理（别回退）：
//  1. 先把字符串字面量挖空再找 token —— 否则格式串里写了字段名会被误拦
//  2. 脱敏痕迹必须绑定到命中的那个 token，不能整行扫（`len(` 在 Go 日志里到处都是）
//
// 只判这次新增的行：Write 读回磁盘上的旧内容、Edit 拿 old_string 做底。
// 逃生门：环境变量 HARNESS_SKIP_PII_LOG_GUARD=1。可配置：piiMaskHint —— deny 文案里的团队脱敏函数写法。
package pii_log_guard

import (
	"context"
	"os"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "pii-log-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Edit|Write"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

// piiTokens 是 PII 字段名 / 变量名，只收「单看名字就能确定是个人信息」的。
// 🔴 刻意不收：裸 Name / Address（太泛）、UserName（常作登录账号）、自带脱敏 String() 的专用类型。
var piiTokens = []string{
	"Email", "email", "UserEmail", "userEmail", "user_email",
	"Phone", "phone", "PhoneNumber", "phoneNumber", "phone_number",
	"Mobile", "mobile", "UserMobile", "userMobile", "user_mobile",
	"FullName", "fullName", "full_name", "RealName", "realName", "real_name",
	"FirstName", "firstName", "first_name", "LastName", "lastName", "last_name",
	"IDCard", "IdCard", "idCard", "id_card", "IDCardNo", "IdCardNo", "idCardNo", "id_card_no",
	"HomeAddress", "homeAddress", "home_address", "UserAddress", "userAddress", "user_address",
	"PassportNo", "passportNo", "passport_no",
	"BankCardNo", "bankCardNo", "bank_card_no",
	"UserIP", "userIP", "user_ip",
	"Birthday", "birthday",
}

var (
	logCallRe   = regexp.MustCompile(`\b(?:logger|glog|klog|log)\.(?:Info|Error|Warn|Warning|Debug|Notice|Panic|Fatal)f?\s*\(`)
	piiTokenRe  = regexp.MustCompile(`\b(` + strings.Join(piiTokens, "|") + `)\b`)
	sanitizerRe = regexp.MustCompile(`(?:Masked\w*|Mask\w*|mask|Desensitiz\w*|[Rr]edact\w*|len|md5\w*|MD5\w*|[Ss]ha\d+\w*|[Hh]ash\w*)\s*\(\s*[\w.$[\]]*$`)
	emptyCheck  = regexp.MustCompile(`^\s*(?:!=|==)\s*""`)
	dqString    = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	btString    = regexp.MustCompile("`[^`]*`")
)

// blankStringLiterals 把字符串字面量挖空，避免格式串里的字段名被当成变量。
func blankStringLiterals(line string) string {
	return btString.ReplaceAllLiteralString(dqString.ReplaceAllLiteralString(line, `""`), "``")
}

// LineVerdict 单行判定：返回命中的 token，空 = 放行。
func LineVerdict(raw string) string {
	if !logCallRe.MatchString(raw) {
		return ""
	}
	if t := strings.TrimSpace(raw); strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") {
		return "" // 整行注释 / 块注释续行
	}
	line := blankStringLiterals(raw) // 先挖字符串，再截行尾注释（避免挖到 URL 里的 //）
	if i := strings.Index(line, "//"); i >= 0 {
		line = line[:i]
	}
	if !logCallRe.MatchString(line) {
		return ""
	}
	for _, m := range piiTokenRe.FindAllStringSubmatchIndex(line, -1) {
		if sanitizerRe.MatchString(line[:m[0]]) || emptyCheck.MatchString(line[m[1]:]) {
			continue // 被包在脱敏 / len / hash 调用里，或在判空
		}
		return line[m[2]:m[3]]
	}
	return ""
}

// Hit 是一次命中。
type Hit struct {
	Line  string
	Token string
}

// Verdict 只判这次新增的行。base 为 nil 表示去读磁盘（Write）。
func Verdict(filePath, newText string, base *string) *Hit {
	if !strings.HasSuffix(filePath, ".go") || strings.HasSuffix(filePath, "_test.go") || newText == "" {
		return nil
	}
	baseText := ""
	if base != nil {
		baseText = *base
	} else if b, err := os.ReadFile(filePath); err == nil {
		baseText = string(b)
	}
	baseLines := map[string]bool{}
	for _, l := range strings.Split(baseText, "\n") {
		baseLines[strings.TrimSpace(l)] = true
	}
	for _, raw := range strings.Split(newText, "\n") {
		if baseLines[strings.TrimSpace(raw)] {
			continue // 存量行
		}
		if tok := LineVerdict(raw); tok != "" {
			return &Hit{Line: head(strings.TrimSpace(raw), 160), Token: tok}
		}
	}
	return nil
}

func head(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// texts 从 tool_input 取「新内容」与「底本」：MultiEdit / Write（底本读磁盘）/ Edit。
func texts(in map[string]any) (string, *string) {
	if edits, ok := in["edits"].([]any); ok {
		var nw, old []string
		for _, e := range edits {
			m, _ := e.(map[string]any)
			if s, _ := m["new_string"].(string); s != "" {
				nw = append(nw, s)
			}
			if s, _ := m["old_string"].(string); s != "" {
				old = append(old, s)
			}
		}
		b := strings.Join(old, "\n")
		return strings.Join(nw, "\n"), &b
	}
	if v, ok := in["content"]; ok {
		s, _ := v.(string)
		return s, nil
	}
	nw, _ := in["new_string"].(string)
	old, _ := in["old_string"].(string)
	return nw, &old
}

// Reason 是 deny 文案。
func Reason(h *Hit, maskHint string) string {
	return "🔴 这行日志把个人信息 `" + h.Token + "` 按裸值打了出去，写进去就等于泄漏到日志：\n" +
		"    " + h.Line + "\n\n" +
		"同一形状通常不止一处；`%+v` / Marshal 打整包结构体时，其中的 PII 字段也会一并进日志。\n\n" +
		"改法三选一：\n" +
		"  1. 脱敏：" + maskHint + "\n" +
		"  2. 给结构体加 LogString()，日志只打摘要（nil 安全）\n" +
		"  3. 只打长度或条数：len(x)\n\n" +
		"判据出处：docs/security/pii-in-logs.md\n" +
		"确属误报时的逃生门：HARNESS_SKIP_PII_LOG_GUARD=1"
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if c.Env("HARNESS_SKIP_PII_LOG_GUARD") == "1" || p.ToolInput == nil {
		return hookio.Pass()
	}
	nw, base := texts(p.ToolInput)
	h := Verdict(p.FilePath(), nw, base)
	if h == nil {
		return hookio.Pass()
	}
	return hookio.Deny(Reason(h, c.String("piiMaskHint", "MaskEmail(x) / MaskPhone(x)（用团队已有的脱敏函数）", "")))
}
