package tool_ref_verify

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Finding 是一条发现。
type Finding struct {
	Level      string   `json:"level"`
	Kind       string   `json:"kind"`
	Scope      string   `json:"scope"`
	File       string   `json:"file"`
	Line       int      `json:"line"`
	Ref        string   `json:"ref"`
	Actual     []string `json:"actual,omitempty"`
	Fix        *string  `json:"fix,omitempty"`
	Detail     string   `json:"detail"`
	Candidates []string `json:"candidates,omitempty"`
}

var (
	hardClaimRe = regexp.MustCompile(`(🔴|必须|不能|禁止|一律|只能)`)
	implRe      = regexp.MustCompile(`(?:tools|hooks)/[A-Za-z0-9/_.-]+\.js`)
	// 台账/事故簿天生按日期记录历史，判据 4 对它必然全中 —— 整类排除
	ledgerRe = regexp.MustCompile(`(failure-mode|changelog|CHANGELOG|-ledger)`)
	// 实现文件里的「自述改造」：「YYYY-MM-DD 改造：从 A 改成 B」
	rewriteRe = regexp.MustCompile(`(20\d\d-\d\d-\d\d)\s*(?:起|后)?\s*(改造|推翻|改成|不再|已废|废弃|反过来)[：:]?\s*([^\n*]{0,60})`)
	dateRe    = regexp.MustCompile(`20\d\d-\d\d-\d\d`)
	goneOkRe  = regexp.MustCompile(`已不存在|已失效|已没了|不要再用|无此工具|随工作区一起丢`)
	bareOkRe  = regexp.MustCompile(`过期|原来写的|别再用|不要再用|已失效|错的写法|反例`)
)

// Patterns 是可配置的两组措辞。
type Patterns struct{ Absence, Negative *regexp.Regexp }

// LoadPatterns 读内置 + 配置追加的措辞。
func (v *Verifier) LoadPatterns() Patterns {
	return Patterns{
		// 🔴 刻意收紧：必须是「工具不存在」的断言，不是业务陈述。
		Absence: extendRe(v.C, `没有工具|无工具|没有工具化|无法自动化|只能手工|只能手动`, "absencePatterns", "HARNESS_TRV_ABSENCE_PATTERNS"),
		// 反例/历史记录的标记：这些行里的「不存在」是在讲过去的错误，不是当前断言
		Negative: extendRe(v.C, `是错的|已作废|已证伪|错结论|反例|曾经|历史|已被.{0,12}推翻|一直可用|一直都在`, "negativeMarkerPatterns", "HARNESS_TRV_NEGATIVE_MARKERS"),
	}
}

type rewrite struct{ date, text string }

// readRewrites 读实现文件头部（前 60 行）注释里的改造声明。
func readRewrites(abs string) []rewrite {
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	ls := strings.Split(string(b), "\n")
	if len(ls) > 60 {
		ls = ls[:60]
	}
	var out []rewrite
	for _, m := range rewriteRe.FindAllStringSubmatch(strings.Join(ls, "\n"), -1) {
		out = append(out, rewrite{m[1], toolutil.Clip(strings.TrimSpace(strings.Join(strings.Fields(m[2]+m[3]), " ")), 70)})
	}
	return out
}

func mdFiles(root string) []string {
	var out []string
	walkFiles(root, ".md", func(p string) { out = append(out, p) })
	return out
}

type scanCtx struct {
	v        *Verifier
	pat      Patterns
	label    string
	rel      string
	catalog  map[string]bool
	idx      map[string][]Loc
	findings []Finding
}

func (s *scanCtx) add(f Finding) {
	f.Scope, f.File = s.label, s.rel
	s.findings = append(s.findings, f)
}

func (s *scanCtx) existsAnywhere(ref string) bool {
	for _, r := range s.v.Repos {
		if _, err := os.Stat(filepath.Join(r.Root, ref)); err == nil {
			return true
		}
	}
	return false
}

func locStr(l Loc) string { return l.Repo + ":" + l.Rel }

// checkPaths 是判据 1 + 3：路径存在性 / catalog 注册。
func (s *scanCtx) checkPaths(line string, no int) {
	for _, m := range pathRefs(line) {
		// 已就地标注「已不存在 / 不要再用」的引用是**正确记录**，不是漂移。
		if !s.existsAnywhere(m) && !goneOkRe.MatchString(line) {
			s.add(movedOrGone(m, no, s.idx[filepath.Base(m)]))
			continue
		}
		if id := strings.TrimSuffix(filepath.Base(m), ".js"); !s.catalog[id] && strings.Contains(m, "tools/bin/") {
			s.add(Finding{Level: "WARN", Kind: "NOT_IN_CATALOG", Line: no, Ref: m, Detail: "路径存在但按关键词搜不到，下一个人仍可能以为没有"})
		}
	}
}

func movedOrGone(m string, no int, real []Loc) Finding {
	f := Finding{Level: "DRIFT", Kind: "PATH_GONE", Line: no, Ref: m, Actual: []string{},
		Detail: "所有工具仓都找不到同名文件 —— 真没了或改了名，按能力反查 catalog"}
	if len(real) == 0 {
		return f
	}
	f.Kind = "PATH_MOVED"
	all := make([]string, 0, len(real))
	for _, r := range real {
		all = append(all, locStr(r))
	}
	f.Actual = all
	fix := locStr(real[0])
	f.Fix = &fix
	if real[0].IsEntry {
		f.Detail = fmt.Sprintf("路径已变。改成稳定入口 %s（%s）——引 tools/bin/，实现路径会变", real[0].Rel, real[0].Repo)
	} else {
		f.Detail = "路径已变：实际在 " + strings.Join(all, " / ") + "（无 bin 入口，只能引实现路径）"
	}
	return f
}

// checkBare 是判据 5：省略 `tools/` 前缀的工具引用。行内已标明是过期写法的属于反例记录，豁免。
func (s *scanCtx) checkBare(line string, no int) {
	if bareOkRe.MatchString(line) {
		return
	}
	for _, bm := range bareRefs(line, s.v.BareDirs) {
		f := Finding{Level: "WARN", Kind: "BARE_PATH", Line: no, Ref: bm,
			Detail: "引用省略了 `tools/` 前缀，且所有工具仓都找不到同名文件 —— 大概率已失效"}
		if real := s.idx[filepath.Base(bm)]; len(real) > 0 {
			fix := locStr(real[0])
			f.Fix = &fix
			f.Detail = "引用省略了 `tools/` 前缀，巡检抓不到 → 写成 " + real[0].Rel
		}
		s.add(f)
	}
}

// checkStale 是判据 4：硬断言 vs 实现里的「改造声明」（不拿 mtime 当判据 —— 全是噪声）。
func (s *scanCtx) checkStale(line string, no int) {
	claimed := dateRe.FindString(line)
	if claimed == "" || !hardClaimRe.MatchString(line) || s.pat.Negative.MatchString(line) || ledgerRe.MatchString(s.rel) {
		return
	}
	seen := map[string]bool{}
	for _, m2 := range implRe.FindAllString(line, -1) {
		if seen[m2] {
			continue
		}
		seen[m2] = true
		for _, r := range s.v.Repos {
			s.staleIn(line, no, claimed, r, m2)
		}
	}
}

func (s *scanCtx) staleIn(line string, no int, claimed string, r Repo, m2 string) {
	abs := filepath.Join(r.Root, m2)
	if _, err := os.Stat(abs); err != nil {
		return
	}
	for _, rw := range readRewrites(abs) {
		if rw.date > claimed {
			s.add(Finding{Level: "DRIFT", Kind: "STALE_HARD_CLAIM", Line: no, Ref: toolutil.Clip(strings.TrimSpace(line), 110),
				Detail: fmt.Sprintf("断言写于 %s，但它引的实现 %s:%s 自己声明过 %s 的改造：「%s」 —— 设计可能已变，引用前必须读实现位复核",
					claimed, r.Name, m2, rw.date, rw.text)})
		}
	}
}

// Scan 扫一批 md，relRoot 用来算相对路径。
func (v *Verifier) Scan(files []string, label, relRoot string, pat Patterns, catalog map[string]bool, idx map[string][]Loc) []Finding {
	s := &scanCtx{v: v, pat: pat, label: label, catalog: catalog, idx: idx}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s.rel, _ = filepath.Rel(relRoot, f)
		for i, line := range strings.Split(string(b), "\n") {
			no := i + 1
			s.checkPaths(line, no)
			s.checkBare(line, no)
			s.checkStale(line, no)
			// 判据 2：「没有工具」类断言
			if pat.Absence.MatchString(line) && !pat.Negative.MatchString(line) {
				s.add(Finding{Level: "CHECK", Kind: "ABSENCE_CLAIM", Line: no, Ref: toolutil.Clip(strings.TrimSpace(line), 120),
					Detail: "断言「没有工具/已丢」——需拿关键词反查 catalog 确认是否假断言"})
			}
		}
	}
	return s.findings
}

var (
	cleanRunes = "`*🔴⚠️✅❌"
	capProseA  = regexp.MustCompile(`([一-龥A-Za-z]{2,10})\s*(?:没有工具|无工具|没有工具化)`)
	capProseB  = regexp.MustCompile(`(?:没有工具化的|没有工具)\s*([一-龥]{2,10})`)
)

func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(cleanRunes, r) || isJSSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isJSSpace 认空白（含全角空格等 Unicode 空白）。
func isJSSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// ExtractCapability 从一行断言里抽出「说的是哪个能力」：表格行取第一格，散文取断言词前后的名词。
func ExtractCapability(line string, absence *regexp.Regexp) []string {
	if strings.Count(line, "|") >= 2 {
		return tableCapability(line, absence)
	}
	var out []string
	add := func(m []string) {
		if m == nil {
			return
		}
		if k := clean(m[1]); len([]rune(k)) >= 2 && !containsStr(out, k) {
			out = append(out, k)
		}
	}
	add(capProseA.FindStringSubmatch(line))
	add(capProseB.FindStringSubmatch(line))
	return out
}

// tableCapability：表格行 `| 建灰度环境 | 🔴 没有工具 |` → 第一格（2~12 字、本身不是断言词）。
func tableCapability(line string, absence *regexp.Regexp) []string {
	cell := ""
	for _, c := range strings.Split(line, "|") {
		if strings.TrimSpace(c) != "" {
			cell = clean(c)
			break
		}
	}
	if n := len([]rune(cell)); n >= 2 && n <= 12 && !absence.MatchString(cell) {
		return []string{cell}
	}
	return nil
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// ConfirmAbsence 对 ABSENCE_CLAIM 做二次确认：抓「这行在说哪个能力」去 catalog 查，查到即 FALSE_ABSENCE。
// 返回 catalog 查询错误（非空 = 工具自己坏了）。
func (v *Verifier) ConfirmAbsence(fs []Finding, absence *regexp.Regexp) []string {
	errs := []string{}
	for i := range fs {
		fd := &fs[i]
		if fd.Kind != "ABSENCE_CLAIM" {
			continue
		}
		// 🔴 关键词必须来自「这行在说哪个能力」，不能拿全行中文词乱抓 —— 那样命中全是噪声。
		kws := ExtractCapability(fd.Ref, absence)
		if len(kws) == 0 {
			fd.Level, fd.Detail = "SKIP", "断言里抽不出可反查的能力关键词，跳过（不下结论）"
			continue
		}
		hits := v.findAll(kws, &errs)
		if len(hits) == 0 {
			fd.Level = "OK_ABSENCE"
			fd.Detail = "断言「没有工具」，catalog 按能力「" + strings.Join(kws, "/") + "」也查不到 —— 断言暂时成立"
			continue
		}
		fd.Level, fd.Kind = "DRIFT", "FALSE_ABSENCE"
		var desc []string
		for _, h := range hits {
			fd.Candidates = append(fd.Candidates, h.ID)
			desc = append(desc, h.ID+"（"+toolutil.Clip(h.Purpose, 40)+"）")
		}
		fd.Detail = "断言「没有工具」，但 catalog 按能力「" + strings.Join(kws, "/") + "」查到了：" + strings.Join(desc, "；") +
			" —— 逐个跑 --describe 确认是不是这件事，是则断言为假"
	}
	return errs
}

func (v *Verifier) findAll(kws []string, errs *[]string) []Hit {
	var hits []Hit
	seen := map[string]bool{}
	for _, k := range kws {
		hs, err := v.CatalogFind(k)
		if err != nil {
			*errs = append(*errs, err.Error())
		}
		for _, h := range hs {
			if !seen[h.ID] {
				seen[h.ID] = true
				hits = append(hits, h)
			}
		}
	}
	return hits
}

type summary struct {
	Drift      int `json:"DRIFT"`
	Warn       int `json:"WARN"`
	VerifiedOK int `json:"absence_claims_verified_ok"`
	Skipped    int `json:"absence_claims_skipped"`
}

type result struct {
	ScannedFiles  int       `json:"scanned_files"`
	Summary       summary   `json:"summary"`
	Drift         []Finding `json:"drift"`
	Warn          []Finding `json:"warn"`
	CatalogErrors []string  `json:"catalog_errors"`
	NextActions   []string  `json:"next_actions"`
}

type report struct {
	Tool   string `json:"tool"`
	Status string `json:"status"`
	Result result `json:"result"`
}

func summarize(findings []Finding) result {
	r := result{Drift: []Finding{}, Warn: []Finding{}}
	for _, f := range findings {
		switch f.Level {
		case "DRIFT":
			r.Drift = append(r.Drift, f)
		case "WARN":
			r.Warn = append(r.Warn, f)
		case "OK_ABSENCE":
			r.Summary.VerifiedOK++
		case "SKIP":
			r.Summary.Skipped++
		}
	}
	r.Summary.Drift, r.Summary.Warn = len(r.Drift), len(r.Warn)
	r.NextActions = []string{"无漂移"}
	if len(r.Drift) > 0 {
		r.NextActions = []string{"逐条修掉 DRIFT：路径改成 catalog 返回的实际用法；假断言删掉并写明实测证据", "修完在同一 commit 里更新对应记忆，别只改文档"}
	}
	return r
}

type labeled struct{ path, label string }

func collect(scope, standards, memory string) []labeled {
	var files []labeled
	if scope == "all" || scope == "standards" {
		for _, d := range []string{"rules", "docs", "skills"} {
			for _, f := range mdFiles(filepath.Join(standards, d)) {
				files = append(files, labeled{f, "standards"})
			}
		}
	}
	if (scope == "all" || scope == "memory") && memory != "" {
		for _, f := range mdFiles(memory) {
			files = append(files, labeled{f, "memory"})
		}
	}
	return files
}

// Verify 跑完整流程，返回报告与退出码。
func (v *Verifier) Verify(scope, standards, memory string) (report, int) {
	files := collect(scope, standards, memory)
	catalog, idx, pat := v.CatalogIDs(), v.BasenameIndex(), v.LoadPatterns()
	var findings []Finding
	for _, lr := range [][2]string{{"standards", standards}, {"memory", memory}} {
		var fs []string
		for _, f := range files {
			if f.label == lr[0] {
				fs = append(fs, f.path)
			}
		}
		if len(fs) > 0 {
			findings = append(findings, v.Scan(fs, lr[0], lr[1], pat, catalog, idx)...)
		}
	}
	errs := v.ConfirmAbsence(findings, pat.Absence)
	r := summarize(findings)
	r.ScannedFiles, r.CatalogErrors = len(files), errs
	// 🔴 catalog 查询失败必须 exit≠0：否则「查不到」会被读成「没有这个工具」，而那正是本工具要防的假绿。
	status, code := "success", 0
	switch {
	case len(errs) > 0:
		status, code = "failed", 2
	case len(r.Drift) > 0:
		status = "no_hit"
	}
	return report{Tool: Name, Status: status, Result: r}, code
}

func run(e *registry.Env) int {
	c := e.Config
	v := NewVerifier(e.Ctx, c)
	// 改规范时要扫**自己那个 worktree**，用 --standards-root 覆盖，否则扫的是没带上你改动的那份。
	standards := toolutil.Val(e.Args, "--standards-root", toolutil.RepoRoot(c))
	memory := c.Path("memoryDir", "", "HARNESS_TRV_MEMORY_DIR")
	rep, code := v.Verify(toolutil.Val(e.Args, "--scope", "all"), standards, memory)
	toolutil.PrintJSON(e.Stdout, rep)
	return code
}
