// Package textscan 是文本类 CI 门共用的「递归 grep」（语义对齐
// `grep -rIn --binary-files=without-match --exclude-dir=… --exclude=…`）。
//
// 使用方：secret-scan、deny-words-check、local-path-check 等门。
//
// 语义与 grep 对齐的几处（门的判据靠它们，改了就是改判据）：
//   - 递归时不跟随符号链接（grep -r 的行为），只看普通文件
//   - 二进制文件（内容含 NUL 字节）整份跳过（--binary-files=without-match）
//   - 按 `\n` 切行、行号从 1 起；末行没有换行符也算一行，文件以换行结尾不多出空行
//   - 显示路径 = 扫描根 + "/" + 相对路径（与 grep -r 打印的形态一致，便于豁免表按相对路径写）
//   - 文件读不到 / 目录走不下去 → 返回 error（调用方按「工具自身坏了」exit 2，不许当绿）
//
// 遍历按字典序，输出稳定（grep 的顺序取决于文件系统，本来就不稳定）。
package textscan

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Options 是排除规则：目录名 / 文件名都按 basename 精确比较（--exclude-dir / --exclude 的常见用法）。
type Options struct {
	ExcludeDirs  []string
	ExcludeFiles []string
	// Match 非 nil 时只收它返回 true 的文件（参数是 basename）。
	Match func(base string) bool
}

// File 是一个已读入的文本文件。
type File struct {
	Path  string   // 显示路径：扫描根 + "/" + 相对路径
	Rel   string   // 相对扫描根的路径（`/` 分隔）
	Lines []string // 按 `\n` 切好的行
}

// Hit 是一处命中。
type Hit struct {
	Path string
	Rel  string
	Line int // 1 起
}

// Join 把扫描根与相对路径拼成 grep 风格的显示路径。
func Join(root, rel string) string {
	if strings.HasSuffix(root, "/") {
		return root + rel
	}
	return root + "/" + rel
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// Load 递归读入 root 下的文本文件。
func Load(root string, o Options) ([]File, error) {
	var out []File
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && contains(o.ExcludeDirs, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !o.wants(d) {
			return nil
		}
		f, ok, rerr := readText(root, p)
		if ok {
			out = append(out, f)
		}
		return rerr
	})
	return out, err
}

// wants 判一个非目录项要不要读：只收普通文件（不跟随符号链接），排除名单与 Match 过滤。
func (o Options) wants(d fs.DirEntry) bool {
	name := d.Name()
	return d.Type().IsRegular() && !contains(o.ExcludeFiles, name) && (o.Match == nil || o.Match(name))
}

func readText(root, p string) (File, bool, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return File{}, false, err
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return File{}, false, nil // 二进制：整份跳过
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return File{}, false, err
	}
	rel = filepath.ToSlash(rel)
	return File{Path: Join(root, rel), Rel: rel, Lines: SplitLines(string(b))}, true, nil
}

// SplitLines 按 `\n` 切行；以换行结尾时不多出末尾空行（与 grep / awk 的记录数一致）。
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// Grep 在已读入的文件里逐行找 re，按文件顺序、行号顺序返回命中。
func Grep(files []File, re *regexp.Regexp) []Hit {
	var out []Hit
	for _, f := range files {
		for i, ln := range f.Lines {
			if re.MatchString(ln) {
				out = append(out, Hit{Path: f.Path, Rel: f.Rel, Line: i + 1})
			}
		}
	}
	return out
}

// ReadLines 读一个配置类文本文件（词表、豁免表），按行返回。
func ReadLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return SplitLines(string(b)), nil
}
