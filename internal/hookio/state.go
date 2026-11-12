package hookio

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
)

var unsafeName = regexp.MustCompile(`[^\w.-]`)

// SessionFile 是会话状态文件路径：<dir>/<净化后的 session_id>.json（空 id → nosession）。
func SessionFile(dir, sessionID string) string {
	if sessionID == "" {
		sessionID = "nosession"
	}
	return filepath.Join(dir, unsafeName.ReplaceAllString(sessionID, "_")+".json")
}

// LoadJSON 读 JSON 状态到 v；读不到 / 解析失败 → false（v 保持调用方给的零值）。
func LoadJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

// SaveJSON 写 JSON 状态（目录 0700、文件 0600）。失败返回 error，调用方一律 fail-open。
func SaveJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// OncePerSession 实现「同一会话、同一签名只提醒一次」：第一次返回 true 并记账，之后返回 false。
// 没配 stateDir → 返回 false（带状态的钩子不生效）。
// 记账写失败时仍返回 true（fail-open：宁可多提醒一次，也不吞掉第一次）。
func OncePerSession(c *config.Config, hook, sessionID, sig string) bool {
	dir, ok := c.StateDir(hook)
	if !ok {
		return false
	}
	path := SessionFile(dir, sessionID)
	st := map[string]int{}
	LoadJSON(path, &st)
	if st[sig] > 0 {
		return false
	}
	st[sig] = 1
	_ = SaveJSON(path, st)
	return true
}
