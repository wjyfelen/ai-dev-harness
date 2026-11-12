package textscan

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndGrep(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a.txt"), "x\nneedle\n")
	write(t, filepath.Join(d, "sub", "b.md"), "needle")
	write(t, filepath.Join(d, ".git", "c"), "needle\n")
	write(t, filepath.Join(d, "node_modules", "m.js"), "needle\n")
	write(t, filepath.Join(d, "skip.allow"), "needle\n")
	write(t, filepath.Join(d, "bin.dat"), "needle\x00\n")
	if err := os.Symlink(filepath.Join(d, "a.txt"), filepath.Join(d, "link.txt")); err != nil {
		t.Fatal(err)
	}
	files, err := Load(d, Options{ExcludeDirs: []string{".git", "node_modules"}, ExcludeFiles: []string{"skip.allow"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range Grep(files, regexp.MustCompile("needle")) {
		got = append(got, h.Rel+":"+string(rune('0'+h.Line)))
	}
	// @positive-control: a.txt 第 2 行与 sub/b.md（末行无换行）必然命中；排除目录 / 排除文件 / 二进制 / 符号链接都不许出现
	want := []string{"a.txt:2", "sub/b.md:1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("命中 %v，期望 %v", got, want)
	}
}

func TestSplitLinesAndJoin(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{{"", 0}, {"a", 1}, {"a\n", 1}, {"a\n\n", 2}, {"a\nb", 2}}
	for _, c := range cases {
		if n := len(SplitLines(c.in)); n != c.want {
			t.Errorf("SplitLines(%q) = %d 行，期望 %d", c.in, n, c.want)
		}
	}
	if Join(".", "x") != "./x" || Join("/r/", "x") != "/r/x" || Join("/r", "x") != "/r/x" {
		t.Error("Join 的显示路径与 grep -r 不一致")
	}
}

func TestLoadUnreadableIsError(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope"), Options{}); err == nil {
		t.Error("扫描根不存在必须报错（不许当成零命中）")
	}
}
