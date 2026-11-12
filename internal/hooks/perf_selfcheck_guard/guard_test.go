package perf_selfcheck_guard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// explainPat 是测试注入的「取过执行计划」形态。
const explainPat = `\bEXPLAIN\s+(?:ANALYZE\s+|FORMAT\s*=\s*\w+\s+)?SELECT\b`

var measureTools = []string{"tool-a", "tool-b", "tool-c", "tool-d"}

func measurer() Measurer {
	return NewMeasurer(measureTools, regexp.MustCompile(`(?i)`+explainPat))
}

type eqCase struct {
	name      string
	got, want any
}

func runEq(t *testing.T, cases []eqCase) {
	t.Helper()
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s：期望 %#v 实得 %#v", c.name, c.want, c.got)
		}
	}
}

func kinds(hs []Hit, file string) []string {
	out := []string{}
	for _, h := range hs {
		if file == "" || h.File == file {
			out = append(out, h.Kind)
		}
	}
	return out
}

// 取数判定用例。
func TestMeasurements(t *testing.T) {
	m := measurer()
	runEq(t, []eqCase{
		{"配置的取数命令算取数", m.Of(`tools/tool-a --sql "SELECT 1"`), []string{"tool-a"}},
		{"日志命令算取数", m.Of("cd ~/x && tools/tool-b --since 1h"), []string{"tool-b"}},
		{"监控命令算取数", m.Of("tools/tool-c --kind db"), []string{"tool-c"}},
		{"EXPLAIN 算取数", m.Of(`mysql -e "EXPLAIN SELECT * FROM t WHERE id=1"`), []string{"EXPLAIN"}},
		{"EXPLAIN ANALYZE 也算", m.Of(`psql -c "explain analyze select 1"`), []string{"EXPLAIN"}},
		{"🔴 只是提到工具名不算", m.Of(`echo "记得跑 tool-a 量一下"`), []string(nil)},
		{"无关命令不算", m.Of("go test ./..."), []string(nil)},
		{"一条命令两段都算", m.Of("tools/tool-a --x && tools/tool-b --y"), []string{"tool-a", "tool-b"}},
		{"经解释器跑带扩展名的工具也算", m.Of("python3 bin/tool-a.py --x"), []string{"tool-a"}},
		{"echo 只提到裸名不算", m.Of("echo tool-a"), []string(nil)},
		{"没配取数命令 → 只认 EXPLAIN", NewMeasurer(nil, m.Explain).Of("tools/tool-a"), []string(nil)},
	})
}

func TestPerfHits(t *testing.T) {
	diff := strings.Join([]string{"+++ b/a/dao.go", "@@ -10,0 +11,3 @@", "+	rows, err := conn.SelectContext(ctx, &out, stmt, id)",
		"+	// 这行是注释，不算", "+	x := 1", "+++ b/a/dao_test.go", "@@ -1,0 +1,1 @@", "+	rows, err := conn.SelectContext(ctx, &out, stmt, id)",
		"+++ b/b/client.go", "@@ -5,0 +6,1 @@", "+	resp, err := httpClient.Get(ctx, url)", "+++ b/c/sql.go", "@@ -1,0 +2,1 @@",
		"+	const stmt = `SELECT MIN(created_at) FROM orders WHERE user_id = ?`"}, "\n")
	hits := PerfHitsOfDiff(diff)
	anyTest, anyComment, daoLine := false, false, 0
	for _, h := range hits {
		anyTest = anyTest || strings.HasSuffix(h.File, "_test.go")
		anyComment = anyComment || strings.HasPrefix(h.Text, "//")
		if h.File == "a/dao.go" {
			daoLine = h.Line
		}
	}
	sqlDiff := strings.Join([]string{"+++ b/migrations/0001_add_index.sql", "@@ -0,0 +1,3 @@", "+ALTER TABLE orders ADD INDEX idx_user (user_id)",
		"+-- SQL 注释行不算", "+INSERT INTO orders (id) VALUES (1)", "+++ b/internal/foo/search.go", "@@ -40,0 +41,2 @@",
		"+FROM orders o FORCE INDEX (idx_user)", "+LEFT JOIN users u ON u.id = o.user_id"}, "\n")
	sqlHits := PerfHitsOfDiff(sqlDiff)
	runEq(t, []eqCase{
		{"命中新增的 DB 执行", kinds(hits, "a/dao.go"), []string{"DB·执行"}},
		{"🔴 测试文件不算", anyTest, false},
		{"命中外呼", kinds(hits, "b/client.go"), []string{"外呼"}},
		{"命中裸 SQL", kinds(hits, "c/sql.go"), []string{"DB·裸 SQL"}},
		{"注释行不算", anyComment, false},
		{"行号从 hunk 头算起", daoLine, 11},
		{".sql 文件算 DB 操作", kinds(sqlHits, "migrations/0001_add_index.sql"), []string{"DB·SQL 文件", "DB·SQL 文件"}},
		{"跨行 SQL：FORCE INDEX / LEFT JOIN 命中", kinds(sqlHits, "internal/foo/search.go"), []string{"DB·SQL 片段", "DB·SQL 片段"}},
	})
}

func TestShouldBlock(t *testing.T) {
	shouldBlock := func(hitCount int, runs []string) bool { return hitCount > 0 && len(runs) == 0 }
	runEq(t, []eqCase{
		// @positive-control: 新增读库 + 本会话零取数 → 必须拦；判成放行说明本门坏了。
		{"新增读库 + 零取数 → 拦", shouldBlock(3, nil), true},
		{"新增读库 + 量过了 → 放行", shouldBlock(3, []string{"EXPLAIN"}), false},
		{"没新增读库 → 放行（哪怕没量）", shouldBlock(0, nil), false},
	})
}

func TestJoins(t *testing.T) {
	jk, dot := "JOIN", "."
	runEq(t, []eqCase{
		{"3 表关联 → 计 3", JoinCountOfDiff("+++ b/s.go\n+SELECT * FROM a\n+" + jk + " b ON b.id = a.id\n+" + jk + " c ON c.id = a.id\n+" + jk + " d ON d.id = a.id\n").Count, 3},
		{"单关联 → 计 1", JoinCountOfDiff("+++ b/s.go\n+SELECT * FROM a LEFT " + jk + " b ON b.id = a.id\n").Count, 1},
		{"🔴 strings.Join / 变量名 join_count 不算", JoinCountOfDiff("+++ b/u.go\n+return strings.Join(xs, \",\")\n+var join_count = 0\n").Count, 0},
		{"两条 SQL 各自 1 个 join 不窜成 2", JoinCountOfDiff("+++ b/s.go\n+SELECT * FROM a " + jk + " b ON b.id=a.id\n \n+SELECT * FROM c " + jk + " d ON d.id=c.id\n").Count, 1},
		{"🔴 硬门：4 表关联超限", JoinCountOfDiff("+++ b/s.go\n+FROM a "+jk+" b ON b.id=a.id "+jk+" c ON c.id=a.id "+jk+" d ON d.id=a.id\n").Count >= JoinHardLimit, true},
		{"squirrel 3 个连写联表 → 硬门计 3", JoinCountOfDiff("+++ b/dao/x.go\n+b := sq" + dot + "From(\"t\")" + dot + "LeftJoin(\"a ON a.id=t.id\")" + dot + "LeftJoin(\"b ON b.id=t.id\")" + dot + "LeftJoin(\"c ON c.id=t.id\")\n").Count, 3},
		{"filepath/strings 不冒充联表", JoinCountOfDiff("+++ b/u.go\n+p := filepath.Join(\"a\",\"b\")\n+return strings.Join(xs, \",\")\n").Count, 0},
	})
}

func TestTables(t *testing.T) {
	jk, dot := "JOIN", "."
	runEq(t, []eqCase{
		{"抽表名：FROM 取表名", TableNamesOf("FROM orders o"), []string{"orders"}},
		{"抽表名：左关联取被关联表", TableNamesOf("FROM orders o LEFT " + jk + " users u ON u.id = o.user_id"), []string{"orders", "users"}},
		{"抽表名：反引号 + 别名不抽", TableNamesOf("FROM `orders` o where o.id = 1"), []string{"orders"}},
		{"抽表名：分片后缀摊销为逻辑表名", TableNamesOf("FROM orders_0123 x"), []string{"orders"}},
		{"表级收窄：缺表报出", UnverifiedTables([]Hit{{Text: "FROM orders o"}, {Text: "LEFT " + jk + " users u ON u.id = o.user_id"}},
			[]Run{{Tool: "EXPLAIN", Tables: []string{"orders"}}}), []string{"users"}},
		{"表级收窄：涉及的表都验过 → 空", UnverifiedTables([]Hit{{Text: "FROM orders o"}}, []Run{{Tool: "EXPLAIN", Tables: []string{"orders"}}}), []string{}},
		{"取数命令：--table 也算验证的表", TablesOfCommand("node tools/tool-d.js --table orders --indexes"), []string{"orders"}},
		{"EXPLAIN 文本里的表算验证过", TablesOfCommand(`mysql -e "EXPLAIN SELECT id FROM orders WHERE user_id=1"`), []string{"orders"}},
		{"链式调用命中", kinds(PerfHitsOfDiff("+++ b/internal/foo/repo.go\n@@ -1,0 +1,2 @@\n+	err := db.Table(\"user_orders\").Where(\"user_id = ?\", id).Find(&rows).Error\n+	n := strings.Count(s, \",\")"), ""), []string{"DB·链式调用"}},
		{"链式 .Table 抽表名", TableNamesOf(`err := db.Table("user_orders").Where("user_id = ?", id).Find(&rows).Error`), []string{"user_orders"}},
		{"纯 .Model 无字面量表名 → 退化为「量没量」关", UnverifiedTables([]Hit{{Text: `db.Model(&UserOrder{}).Where("x=?", v).Find(&r)`}}, []Run{{Tool: "EXPLAIN", Tables: []string{"user_orders"}}}), []string{}},
		{"squirrel 字面量表源抽表名", TableNamesOf(dot + `From("orders")`), []string{"orders"}},
		{"squirrel Insert 首参抽表名", TableNamesOf(`squirrel.Insert("users")`), []string{"users"}},
		{"squirrel Update 首参抽表名", TableNamesOf(`squirrel.Update("order_items")`), []string{"order_items"}},
		{"squirrel 联表抽被关联表", TableNamesOf(dot + `LeftJoin("users u ON u.id = o.user_id")`), []string{"users"}},
		{"squirrel 变量表名不抽", TableNamesOf(dot + "From(fooModel.TableName())"), []string{}},
		{"表级收窄：squirrel 表源缺表报出", UnverifiedTables([]Hit{{Text: dot + `From("orders")`}}, []Run{{Tool: "tool-d", Tables: []string{"other_tbl"}}}), []string{"orders"}},
		{"squirrel 构建器入口命中", kinds(PerfHitsOfDiff("+++ b/dao/x.go\n@@ -1,0 +1,1 @@\n+	q := squirrel.Select(\"*\")"), ""), []string{"DB·SQL 构造"}},
		{"squirrel 联表/表源延续行命中", kinds(PerfHitsOfDiff("+++ b/internal/foo/order.go\n@@ -1,0 +3,2 @@\n+	sq = sq"+dot+"From(\"orders\").Where(squirrel.Eq{\"id\": id})\n+	sq = sq"+dot+"LeftJoin(\"users u ON u.id = sq.user_id\")"), ""), []string{"DB·squirrel 联表", "DB·squirrel 联表"}},
	})
}

func TestSkipAndSynthetic(t *testing.T) {
	sr := func(cmd string) any {
		r, ok := SkipReasonOf(cmd)
		if !ok {
			return nil
		}
		return r
	}
	src := "package x\n\nfunc f(ctx context.Context) {\n\t_, _ = dao.QueryThing(ctx, 1)\n}\n"
	d := SyntheticDiffOfUntracked([]string{"a/b/new.go"}, func(string) (string, bool) { return src, true })
	dh := PerfHitsOfDiff(d)
	first := ""
	if len(dh) > 0 {
		first = dh[0].File
	}
	none := func(string) (string, bool) { return "", false }
	runEq(t, []eqCase{
		{"逃生门带理由 → 放行", sr(`SKIP_PERF_SELFCHECK="纯注释改动" git commit -m x`), "纯注释改动"},
		{"逃生门写 =1 → 不放行", sr("SKIP_PERF_SELFCHECK=1 git commit -m x"), ""},
		{"逃生门空串 → 不放行", sr(`SKIP_PERF_SELFCHECK="" git commit -m x`), ""},
		{"没写逃生门 → nil", sr("git commit -m x"), nil},
		{"未跟踪文件 → 拼成 diff 形状", regexp.MustCompile(`^\n\+\+\+ b/a/b/new\.go\n\+package x`).MatchString(d), true},
		{"未跟踪文件里的查库被扫到", len(dh) > 0, true},
		{"未跟踪文件命中带对文件名", first, "a/b/new.go"},
		{"未跟踪文件读不到 → 跳过不抛", SyntheticDiffOfUntracked([]string{"gone.go"}, none), ""},
		{"未跟踪列表为空 → 空串", SyntheticDiffOfUntracked(nil, func(string) (string, bool) { return "x", true }), ""},
		{"未跟踪文件没有 IO → 不命中", len(PerfHitsOfDiff(SyntheticDiffOfUntracked([]string{"p.go"}, func(string) (string, bool) {
			return "package p\n\nfunc g() int { return 1 }\n", true
		}))), 0},
	})
}

// TestLookbehindRewrite 是 lookbehind 改写处的对照测试。
func TestLookbehindRewrite(t *testing.T) {
	runEq(t, []eqCase{
		{"strings.Count 不算链式", chainCall("n := strings.Count(s, x)"), false},
		{"bytes.Count 不算链式", chainCall("n := bytes.Count(b, x)"), false},
		{"大小写不敏感：Strings.Count 也排除", chainCall("Strings.Count(s)"), false},
		{"db.Count 算链式", chainCall("db.Count(&n)"), true},
		{"scanner.Scan 不算", chainCall("for scanner.Scan() {"), false},
		{"rows.Scan 算", chainCall("rows.Scan(&a)"), true},
		{"同行先排除后命中仍算", chainCall("strings.Count(s); db.Where(x)"), true},
		{"bytes.Join 后跟空格表名不算", countJoins("bytes.Join users"), 0},
		{"strings.join 小写也排除", countJoins("strings.join x"), 0},
		{"普通 join 表名算", countJoins("a join users u"), 1},
	})
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("本机没有 git")
	}
	repo := t.TempDir()
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package p\n"), 0o600)
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "base")
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package p\n\nconst q = `SELECT id FROM orders WHERE x = ?`\n"), 0o600)
	c := config.Load(config.Options{Env: map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent",
		"HARNESS_EXPLAIN_PATTERN": explainPat, "HARNESS_STATE_DIR": t.TempDir(), "HARNESS_CMD_GIT": "git", "HARNESS_MEASURE_TOOLS": strings.Join(measureTools, ",")}})
	call := func(event, cmd string) hookio.Result {
		return run(context.Background(), &hookio.Payload{SessionID: "s", ToolName: "Bash", HookEventName: event, Cwd: repo,
			ToolInput: map[string]any{"command": cmd}}, c)
	}
	first := call("PreToolUse", "git commit -m x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"零取数 → deny 列出命中", first.Kind == hookio.KindDeny && strings.Contains(first.Message, "【DB·裸 SQL】1 处") && strings.Contains(first.Message, "a.go:3")},
		{"=1 逃生门不放行", call("PreToolUse", "SKIP_PERF_SELFCHECK=1 git commit -m x").Kind == hookio.KindDeny},
		{"带理由放行", call("PreToolUse", `SKIP_PERF_SELFCHECK="纯注释" git commit -m x`).IsPass()},
		{"量了别的表 → 仍 deny 点名 orders", call("PostToolUse", `mysql -e "EXPLAIN SELECT 1 FROM users"`).IsPass() &&
			strings.Contains(call("PreToolUse", "git commit -m x").Message, "        orders\n")},
		{"验过 orders → 放行", call("PostToolUse", "node tools/tool-d.js --table orders").IsPass() && call("PreToolUse", "git commit -m x").IsPass()},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("端到端：%s 不成立（首条 %+v）", ck.name, first)
		}
	}
	jk := "JOIN"
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package p\n\nconst q = `SELECT 1 FROM a "+jk+" b ON 1 "+jk+" c ON 1 "+jk+" d ON 1`\n"), 0o600)
	if r := call("PreToolUse", "git commit -m x"); r.Kind != hookio.KindDeny || !strings.Contains(r.Message, "最大 JOIN 数=3") {
		t.Errorf("4 表关联应硬拦，得 %+v", r)
	}
}
