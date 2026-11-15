package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestPrepare(t *testing.T) {
	cases := []struct {
		name, sql, want, why string
	}{
		{"select gets a limit", "SELECT id FROM t", "SELECT id FROM t LIMIT 100", ""},
		{"existing limit kept, trailing semicolon dropped", "select id from t limit 5;", "select id from t limit 5", ""},
		{"show is allowed without limit", "SHOW TABLES", "SHOW TABLES", ""},
		{"write keyword inside a string is fine", "SELECT id FROM t WHERE note = 'please delete me'", "SELECT id FROM t WHERE note = 'please delete me' LIMIT 100", ""},
		{"update is refused", "UPDATE t SET a = 1", "", "only SELECT, WITH, SHOW, DESCRIBE or EXPLAIN is allowed"},
		{"two statements are refused", "SELECT 1; DROP TABLE t", "", "only one statement is allowed"},
		{"select into outfile is refused", "SELECT * FROM t INTO OUTFILE '/tmp/x'", "", "statement contains a write keyword: INTO"},
		{"cte hiding a delete is refused", "WITH x AS (DELETE FROM t RETURNING id) SELECT * FROM x", "", "statement contains a write keyword: DELETE"},
		{"empty is refused", "  ", "", "empty statement"},
	}
	for _, c := range cases {
		got, why := Prepare(c.sql, 100)
		if got != c.want || why != c.why {
			t.Errorf("%s: got %q / %q", c.name, got, why)
		}
	}
}

func TestQuery(t *testing.T) {
	orig := runSQL
	defer func() { runSQL = orig }()
	var ran string
	runSQL = func(_ context.Context, _, stmt string) (string, string, error) {
		ran = stmt
		return "id\tstate\nc1\tlocked\nc2\tused\n", "", nil
	}
	e := Query(context.Background(), "client", "SELECT id, state FROM user_coupon", 10)
	res, _ := e.Result.(map[string]any)
	if e.Status != "ok" || res["row_count"] != 2 || !strings.HasSuffix(ran, "LIMIT 10") {
		t.Fatalf("ok path: %+v ran %q", e, ran)
	}
	runSQL = func(context.Context, string, string) (string, string, error) {
		return "", "ERROR 1146: table missing", errors.New("exit 1")
	}
	if e := Query(context.Background(), "client", "SELECT 1", 10); e.Status != "error" || e.Error.Class != "upstream" {
		t.Fatalf("client failure must be an error, never an empty result: %+v", e)
	}
	// @positive-control: a write statement must be blocked before the client runs.
	ran = ""
	runSQL = func(_ context.Context, _, stmt string) (string, string, error) { ran = stmt; return "", "", nil }
	if e := Query(context.Background(), "client", "DELETE FROM t", 10); e.Status != "blocked" || ran != "" {
		t.Fatalf("write must be blocked without running: %+v ran %q", e, ran)
	}
	if e := Query(context.Background(), "", "SELECT 1", 10); e.Error.Class != "config" {
		t.Fatalf("missing client is a config error: %+v", e)
	}
	if e := Query(context.Background(), "client", "SELECT 1", 5000); e.Status != "blocked" {
		t.Fatalf("limit above the max is refused: %+v", e)
	}
}

func TestDescribeAndExitCodes(t *testing.T) {
	var out bytes.Buffer
	if run([]string{"--describe"}, &out) != 0 || !json.Valid(out.Bytes()) {
		t.Fatalf("--describe must print JSON: %s", out.String())
	}
	out.Reset()
	if code := run([]string{"--sql", "DROP TABLE t"}, &out); code != 1 {
		t.Fatalf("blocked exits 1, got %d: %s", code, out.String())
	}
}
