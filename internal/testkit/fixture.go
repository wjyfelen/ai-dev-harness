package testkit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Fixture 是一个临时 Go 小仓 + 一份会话记录，载荷里的 cwd / transcript_path 指向它们。
type Fixture struct {
	Root       string // 临时根
	Home       string // 空 HOME
	Repo       string // git 仓（main 分支、origin=https://github.com/a/b.git）
	GoFile     string // Repo/internal/x/x.go
	Transcript string // 含「纯追问 → 撤回」与一次 git push 的会话记录
	EmptyConf  string // 内容为 {} 的配置文件
	GitLabConf string // 只含 gitlab.url=https://gitlab.example.com 的配置文件（在仓外）
	GitEnv     []string
}

// NewFixture 建夹具；需要本机有 git（测试依赖，不是被测代码的依赖）。
func NewFixture(t testing.TB) *Fixture {
	t.Helper()
	root := t.TempDir()
	fx := &Fixture{Root: root, Home: filepath.Join(root, "home"), Repo: filepath.Join(root, "repo"),
		Transcript: filepath.Join(root, "transcript.jsonl"), EmptyConf: filepath.Join(root, "empty.json"),
		GitLabConf: filepath.Join(root, "gitlab.json")}
	fx.GoFile = filepath.Join(fx.Repo, "internal", "x", "x.go")
	fx.GitEnv = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + fx.Home, "GIT_CONFIG_NOSYSTEM=1"}
	must(t, os.MkdirAll(fx.Home, 0o700))
	must(t, os.MkdirAll(filepath.Dir(fx.GoFile), 0o700))
	must(t, os.WriteFile(fx.EmptyConf, []byte("{}"), 0o600))
	must(t, os.WriteFile(fx.GitLabConf, []byte(GitLabConfBody), 0o600))
	must(t, os.WriteFile(filepath.Join(fx.Repo, "go.mod"), []byte("module example.com/r\n\ngo 1.21\n"), 0o600))
	must(t, os.WriteFile(fx.GoFile, []byte("package x\n\nfunc F(a int) int {\n\tswitch a {\n\tcase 1:\n\t\treturn 1\n\t}\n\treturn 0\n}\n"), 0o600))
	fx.Git(t, "init", "-q")
	fx.Git(t, "checkout", "-q", "-b", "main")
	fx.Git(t, "add", "-A")
	fx.Git(t, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init")
	fx.Git(t, "remote", "add", "origin", "https://github.com/a/b.git")
	writeTranscript(t, fx.Transcript)
	return fx
}

// GitLabConfBody 是测试用的 GitLab 接入配置：URL 只认配置文件（见 config.GitLab）。
const GitLabConfBody = `{"gitlab":{"url":"https://gitlab.example.com"}}`

// WriteGitLabConf 在 dir 下写一份 GitLabConfBody，返回路径（给没有 Fixture 的测试用）。
func WriteGitLabConf(t testing.TB, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "gitlab.json")
	must(t, os.WriteFile(p, []byte(GitLabConfBody), 0o600))
	return p
}

// Git 在夹具仓里跑 git（隔离的 HOME）。
func (fx *Fixture) Git(t testing.TB, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", fx.Repo}, args...)...)
	cmd.Env = fx.GitEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeTranscript(t testing.TB, path string) {
	lines := []map[string]any{
		{"type": "user", "message": map[string]any{"role": "user", "content": "确定吗？"}},
		{"type": "assistant", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": "我之前判断错了"}}}},
		{"type": "assistant", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "name": "Bash",
				"input": map[string]any{"command": "git push origin feat/x"}}}}},
	}
	var sb strings.Builder
	for _, l := range lines {
		b, _ := json.Marshal(l)
		sb.Write(b)
		sb.WriteByte('\n')
	}
	must(t, os.WriteFile(path, []byte(sb.String()), 0o600))
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
