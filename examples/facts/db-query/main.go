// Command db-query is an example atomic fact tool: run one read-only SQL query
// and return the rows. It shows the contract (see ../README.md); point it at
// your own database client through FACTS_DB_CLI.
//
//	FACTS_DB_CLI='mysql --batch --raw -h127.0.0.1 -ureadonly shop' \
//	  go run ./examples/facts/db-query --sql "SELECT id, state FROM user_coupon WHERE order_id = 'o1'"
//
// Safety is enforced here, not left to the caller: only one statement, only
// read statements, and a row limit is always applied. Use a read-only database
// account as well; the tool's check is a second line, not the first.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/examples/facts/envelope"
)

const (
	defaultLimit = 100
	maxLimit     = 1000
	timeout      = 30 * time.Second
)

var describe = map[string]any{
	"tool":      "db-query",
	"purpose":   "run one read-only SQL statement and return the rows",
	"read_only": true,
	"usage":     "db-query --sql '<SELECT ...>' [--limit N]",
	"params": map[string]any{
		"--sql":   "one statement; must start with SELECT, WITH, SHOW, DESCRIBE, DESC or EXPLAIN",
		"--limit": fmt.Sprintf("row limit appended to SELECT / WITH without LIMIT; default %d, max %d", defaultLimit, maxLimit),
	},
	"config": map[string]any{"FACTS_DB_CLI": "shell command of a database client that reads SQL on stdin and prints tab-separated rows with a header line"},
	"response": map[string]any{
		"ok":      "result: {columns, rows, row_count, sql}",
		"blocked": "error.class=unsafe: not a single read statement",
		"error":   "error.class=config | timeout | upstream",
	},
}

var (
	readStart = regexp.MustCompile(`(?i)^\s*(SELECT|WITH|SHOW|DESCRIBE|DESC|EXPLAIN)\b`)
	writeWord = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|REPLACE|MERGE|UPSERT|DROP|ALTER|CREATE|TRUNCATE|RENAME|GRANT|REVOKE|CALL|EXEC|EXECUTE|LOCK|UNLOCK|SET|LOAD|COPY|INTO|OUTFILE|DUMPFILE|HANDLER)\b`)
	quoted    = regexp.MustCompile("'(?:[^'\\\\]|\\\\.)*'|\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")
	comment   = regexp.MustCompile(`(?s)/\*.*?\*/|--[^\n]*|#[^\n]*`)
	hasLimit  = regexp.MustCompile(`(?i)\bLIMIT\s+\d+`)
	selectish = regexp.MustCompile(`(?i)^\s*(SELECT|WITH)\b`)
)

// Prepare checks that sql is a single read statement and applies the limit.
// It returns the statement to run, or a reason it was refused.
func Prepare(sql string, limit int) (string, string) {
	stmt := strings.TrimSpace(sql)
	stmt = strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
	bare := comment.ReplaceAllString(quoted.ReplaceAllString(stmt, "''"), " ")
	switch {
	case stmt == "":
		return "", "empty statement"
	case strings.Contains(bare, ";"):
		return "", "only one statement is allowed"
	case !readStart.MatchString(bare):
		return "", "only SELECT, WITH, SHOW, DESCRIBE or EXPLAIN is allowed"
	case writeWord.MatchString(bare):
		return "", "statement contains a write keyword: " + writeWord.FindString(bare)
	}
	if selectish.MatchString(bare) && !hasLimit.MatchString(bare) {
		stmt += fmt.Sprintf(" LIMIT %d", limit)
	}
	return stmt, ""
}

// ParseTSV turns client output (header line, then tab-separated rows) into a result.
func ParseTSV(out string) map[string]any {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return map[string]any{"columns": []string{}, "rows": [][]string{}, "row_count": 0}
	}
	rows := make([][]string, 0, len(lines)-1)
	for _, l := range lines[1:] {
		rows = append(rows, strings.Split(l, "\t"))
	}
	return map[string]any{"columns": strings.Split(lines[0], "\t"), "rows": rows, "row_count": len(rows)}
}

// runSQL runs the client; replaced in tests.
var runSQL = func(ctx context.Context, cli, stmt string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", cli)
	cmd.Stdin = strings.NewReader(stmt)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// Query is the whole tool minus flag parsing.
// The safety checks run before anything else, so a write statement is
// refused the same way whether or not a client is configured.
func Query(ctx context.Context, cli, sql string, limit int) envelope.Envelope {
	if limit < 1 || limit > maxLimit {
		return envelope.Blocked(fmt.Sprintf("--limit must be 1..%d", maxLimit), "lower --limit or narrow the WHERE clause")
	}
	stmt, why := Prepare(sql, limit)
	if why != "" {
		return envelope.Blocked(why, "rewrite as a single read-only statement; writes go through the team's change process, not this tool")
	}
	if cli == "" {
		return envelope.Fail("config", "FACTS_DB_CLI is not set", "set FACTS_DB_CLI to a read-only database client command")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, stderr, err := runSQL(ctx, cli, stmt)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return envelope.Fail("timeout", "query did not finish within "+timeout.String(), "add a selective WHERE on an indexed column, or lower --limit")
	case err != nil:
		return envelope.Fail("upstream", strings.TrimSpace(stderr), "check the statement and the database client; this is not an empty result")
	}
	res := ParseTSV(out)
	res["sql"] = stmt
	return envelope.OK(res)
}

func run(args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("db-query", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sql := fs.String("sql", "", "")
	limit := fs.Int("limit", defaultLimit, "")
	desc := fs.Bool("describe", false, "")
	if err := fs.Parse(args); err != nil {
		return envelope.Print(stdout, envelope.Fail("config", err.Error(), "run with --describe for the parameters"))
	}
	if *desc {
		b, _ := json.MarshalIndent(describe, "", "  ")
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	return envelope.Print(stdout, Query(context.Background(), os.Getenv("FACTS_DB_CLI"), *sql, *limit))
}

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }
