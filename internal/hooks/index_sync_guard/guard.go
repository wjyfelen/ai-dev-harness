package index_sync_guard

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/transcript"
)

// MemRes 是 memory 目录相关正则。
type MemRes struct {
	Idx      string
	file     *regexp.Regexp // <dirPat>(?P<tail>[^/]+\.md)$，tail ≠ Idx 由代码判（RE2 无断言，代替 `(?!idx$)`）
	index    *regexp.Regexp
	Redirect string
}

// FileMatch 判 f 是不是 memory 下的条目文件（非索引自身）。
func (m *MemRes) FileMatch(f string) bool {
	sm := m.file.FindStringSubmatch(f)
	return sm != nil && sm[m.file.SubexpIndex("tail")] != m.Idx
}

// DraftRes 是草稿目录相关正则。
type DraftRes struct {
	Dir       string
	file      *regexp.Regexp
	index     *regexp.Regexp
	indexPath *regexp.Regexp
}

// NewMemRes 由 memoryPathPattern 与 memoryIndexName 构造；任一为空或编译失败 → nil（判据 ① 不生效）。
// 🔴 dirPat 里写了 RE2 不支持的语法（断言 / 反向引用）→ 编译失败 → 不生效。
func NewMemRes(dirPat, idx string) *MemRes {
	if dirPat == "" || idx == "" {
		return nil
	}
	file, err1 := regexp.Compile(dirPat + `(?P<tail>[^/]+\.md)$`)
	index, err2 := regexp.Compile(dirPat + regexp.QuoteMeta(idx) + `$`)
	if err1 != nil || err2 != nil {
		return nil
	}
	return &MemRes{Idx: idx, file: file, index: index, Redirect: dirPat + `[\w.-]+\.md`}
}

// NewDraftRes 由 draftDir 与 draftIdPattern 构造；draftDir 空或编译失败 → nil（判据 ② 不生效）。
func NewDraftRes(dir, idPat string) *DraftRes {
	dir = strings.TrimRight(strings.TrimLeft(dir, "/"), "/")
	if dir == "" {
		return nil
	}
	d := regexp.QuoteMeta(dir)
	file, err1 := regexp.Compile(`(?:^|\/)` + d + `\/(` + idPat + `)\/[^/]+\.md$`)
	index, err2 := regexp.Compile(`(?:^|\/)` + d + `\/README\.md$`)
	ip, err3 := regexp.Compile(`^(.*)\/(` + d + `\/README\.md)$`)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	return &DraftRes{Dir: dir, file: file, index: index, indexPath: ip}
}

func memResOf(c *config.Config) *MemRes {
	return NewMemRes(c.String("memoryPathPattern", "", "HARNESS_MEMORY_PATH_PATTERN"), c.String("memoryIndexName", "", "HARNESS_MEMORY_INDEX_NAME"))
}

func draftResOf(c *config.Config) *DraftRes {
	return NewDraftRes(c.String("draftDir", "", "HARNESS_DRAFT_DIR"), c.String("draftIdPattern", `[\w-]+`, "HARNESS_DRAFT_ID_PATTERN"))
}

var multiSlash = regexp.MustCompile(`/{2,}`)

// CandIndexPathOf 由草稿文件路径推出 `<draftDir>/README.md` 的绝对路径。
// 不能用正则替换：`(?:^|\/)` 会把前导斜杠一起吃掉；相对路径要绝对化，否则 blob 查找匹配不上。
func CandIndexPathOf(f string, r *DraftRes) string {
	if r == nil {
		return ""
	}
	loc := r.file.FindStringIndex(f)
	if loc == nil {
		return ""
	}
	prefix := f[:loc[0]]
	base := r.Dir + "/README.md"
	if prefix != "" {
		base = prefix + "/" + base
	}
	a, err := filepath.Abs(multiSlash.ReplaceAllString(base, "/"))
	if err != nil {
		return ""
	}
	return a
}

// ReadFunc 读文件内容；ok=false = 读不到。
type ReadFunc func(p string) (string, bool)

// MtimeFunc 取 mtime（毫秒）；ok=false = 取不到。
type MtimeFunc func(p string) (float64, bool)

// MakeReadFile 是索引文件的取数器：`<remote>/<主干>` 的 blob 与工作区，任一含这个 id 就算登记了（两边取并集 = fail-open）。
func MakeReadFile(ctx context.Context, c *config.Config, r *DraftRes) ReadFunc {
	return func(p string) (string, bool) {
		var parts []string
		diskOK := false
		if b, err := os.ReadFile(p); err == nil {
			diskOK = true
			if len(b) > 0 {
				parts = append(parts, string(b))
			}
		}
		blob, blobOK := readBlob(ctx, c, r, p)
		if !diskOK && !blobOK {
			return "", false
		}
		if blob != "" {
			parts = append([]string{blob}, parts...)
		}
		return strings.Join(parts, "\n"), true
	}
}

// readBlob 只对仓内索引查 blob（memory 文件不在 git 里）；没配 git 命令 → 不查。
func readBlob(ctx context.Context, c *config.Config, r *DraftRes, p string) (string, bool) {
	if r == nil || c.Cmd("git") == "" {
		return "", false
	}
	m := r.indexPath.FindStringSubmatch(p)
	if m == nil {
		return "", false
	}
	for _, b := range c.DefaultBranches(ctx, m[1]) {
		if out, err := gitx.Run(ctx, c, m[1], "show", c.GitRemote()+"/"+b+":"+m[2]); err == nil {
			return out, true
		}
	}
	return "", false
}

// memIndexPathOf 由 memory 下某个条目文件推出同目录的索引路径。
func memIndexPathOf(memFile, idx string) string {
	i := strings.LastIndex(memFile, "/")
	if i < 0 {
		return ""
	}
	return memFile[:i] + "/" + idx
}

// Verdict 返回提醒条目，空 = 不提醒。
func Verdict(touched []string, read ReadFunc, mtime MtimeFunc, r *DraftRes, m *MemRes) []string {
	var files []string
	for _, f := range touched {
		if f != "" {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil
	}
	var out []string
	if msg := memVerdict(files, mtime, m); msg != "" {
		out = append(out, msg)
	}
	if msg := draftVerdict(files, read, r); msg != "" {
		out = append(out, msg)
	}
	return out
}

func memVerdict(files []string, mtime MtimeFunc, m *MemRes) string {
	if m == nil {
		return ""
	}
	var changed []string
	for _, f := range files {
		if m.FileMatch(f) {
			changed = append(changed, f)
		}
		if m.index.MatchString(f) {
			return "" // 索引本轮改过
		}
	}
	if len(changed) == 0 || indexIsFresh(changed, mtime, m.Idx) {
		return ""
	}
	names := make([]string, 0, len(changed))
	for _, f := range changed {
		names = append(names, "    "+f[strings.LastIndex(f, "/")+1:])
	}
	return "memory 改了 " + strconv.Itoa(len(changed)) + " 个文件，但 " + m.Idx + " 的索引行没动：\n" +
		strings.Join(names, "\n") +
		"\n  recall 是按索引行的 description 判相关性的——索引不提新内容，新增的那部分召回不到。" +
		"\n  追加内容后把那一行的描述一起改掉。"
}

// indexIsFresh：mtime 复核——touched 认不出「用脚本写文件」。索引不比任何一个被改的条目旧 → 跟上了。
func indexIsFresh(changed []string, mtime MtimeFunc, idx string) bool {
	if mtime == nil {
		return false
	}
	ip := memIndexPathOf(changed[0], idx)
	if ip == "" {
		return false
	}
	idxM, ok := mtime(ip)
	if !ok {
		return false
	}
	newest := 0.0
	for _, f := range changed {
		if v, ok := mtime(f); ok && v > newest {
			newest = v
		}
	}
	return newest > 0 && idxM >= newest
}

func draftVerdict(files []string, read ReadFunc, r *DraftRes) string {
	if r == nil {
		return ""
	}
	ids, idxChanged := draftIDs(files, r)
	if len(ids) == 0 || idxChanged {
		return ""
	}
	missing := missingIDs(files, ids, read, r)
	if len(missing) == 0 {
		return ""
	}
	return r.Dir + "/" + strings.Join(missing, ", ") + " 下写了草稿，但 " + r.Dir + "/README.md 索引里没有这个 id。\n" +
		"  草稿区不参与路由，只靠这份索引被找到——不登记就检索不到。"
}

// draftIDs 是本轮写过的草稿 id（保序去重），以及索引本身有没有在本轮被改。
func draftIDs(files []string, r *DraftRes) (ids []string, idxChanged bool) {
	seen := map[string]bool{}
	for _, f := range files {
		if m := r.file.FindStringSubmatch(f); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			ids = append(ids, m[1])
		}
		idxChanged = idxChanged || r.index.MatchString(f)
	}
	return ids, idxChanged
}

// missingIDs 是索引里没有的 id；读不到索引文件 → fail-open（返回空，不提醒）。
func missingIDs(files, ids []string, read ReadFunc, r *DraftRes) []string {
	idxPath := ""
	for _, f := range files {
		if idxPath = CandIndexPathOf(f, r); idxPath != "" {
			break
		}
	}
	if idxPath == "" {
		return nil
	}
	text, ok := read(idxPath)
	if !ok {
		return nil
	}
	var missing []string
	for _, id := range ids {
		if !strings.Contains(text, id) {
			missing = append(missing, id)
		}
	}
	return missing
}

var writeTools = map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true}

// ExtractTouched 从 transcript 行提取「本轮真正写过」的目标路径（保序去重）。
// 只认写类工具的 file_path 与 Bash 的显式重定向写入目标；Read、stat/ls/grep 里出现的路径不算「写」。
func ExtractTouched(lines []map[string]any, r *DraftRes, m *MemRes) []string {
	redir := redirRe(r, m)
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, rec := range lines {
		msg, _ := rec["message"].(map[string]any)
		content, _ := msg["content"].([]any)
		for _, x := range content {
			c, _ := x.(map[string]any)
			if t, _ := c["type"].(string); t != "tool_use" {
				continue
			}
			inp, _ := c["input"].(map[string]any)
			name, _ := c["name"].(string)
			if fp, _ := inp["file_path"].(string); fp != "" && writeTools[name] {
				add(fp)
			}
			if cmd, _ := inp["command"].(string); cmd != "" && redir != nil {
				for _, mm := range redir.FindAllStringSubmatch(cmd, -1) {
					add(mm[1])
				}
			}
		}
	}
	return out
}

func redirRe(r *DraftRes, m *MemRes) *regexp.Regexp {
	var alts []string
	if m != nil {
		alts = append(alts, m.Redirect)
	}
	if r != nil {
		alts = append(alts, regexp.QuoteMeta(r.Dir)+`\/[\w./-]+\.md`)
	}
	if len(alts) == 0 {
		return nil
	}
	re, err := regexp.Compile(`(?:>>?|cat >>?|--file)\s+(\S*(?:` + strings.Join(alts, "|") + `))`)
	if err != nil {
		return nil
	}
	return re
}

var unsafeName = regexp.MustCompile(`[^\w.-]`)

// AlreadyReminded 一会话一次：已提醒过返回 true；否则记下并返回 false（写失败 fail-open）。
func AlreadyReminded(dir, sid string, now int64) bool {
	if sid == "" {
		sid = "nosession"
	}
	f := filepath.Join(dir, unsafeName.ReplaceAllString(sid, "_")+".done")
	if _, err := os.Stat(f); err == nil {
		return true
	}
	if os.MkdirAll(dir, 0o700) == nil {
		_ = os.WriteFile(f, []byte(strconv.FormatInt(now, 10)), 0o600)
	}
	return false
}

func statMtime(p string) (float64, bool) {
	st, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	return float64(st.ModTime().UnixNano()) / 1e6, true
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.TranscriptPath == "" { // stop_hook_active 由 hookrun 按 HonorStopHookActive 放行
		return hookio.Pass()
	}
	r, m := draftResOf(c), memResOf(c)
	if r == nil && m == nil { // 两条判据都没配 → 不生效
		return hookio.Pass()
	}
	touched := ExtractTouched(transcript.Lines(p.TranscriptPath), r, m)
	msgs := Verdict(touched, MakeReadFile(ctx, c, r), statMtime, r, m)
	if len(msgs) == 0 {
		return hookio.Pass()
	}
	dir, ok := c.StateDir("index-sync")
	if !ok || AlreadyReminded(dir, p.SessionID, c.Now().UnixMilli()) {
		return hookio.Pass()
	}
	items := make([]string, 0, len(msgs))
	for i, s := range msgs {
		items = append(items, "  "+strconv.Itoa(i+1)+". "+s)
	}
	return hookio.Block("⚠️ 判据提醒（不是错误，本会话只提醒这一次）\n\n" +
		"写了内容，但索引没跟：\n\n" +
		strings.Join(items, "\n\n") +
		"\n\n判据：rules/always-on.md §0.6——写下任何一条之前先答「什么时机、什么机制看见它」。" +
		"\n索引行就是那个机制，缺了它内容等于没落地。\n")
}
