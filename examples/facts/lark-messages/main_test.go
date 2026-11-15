package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func fake(out, stderr string, err error) func(context.Context, string, []string) (string, string, error) {
	return func(context.Context, string, []string) (string, string, error) { return out, stderr, err }
}

func TestRead(t *testing.T) {
	orig := runCLI
	defer func() { runCLI = orig }()
	cases := []struct {
		name   string
		chat   string
		run    func(context.Context, string, []string) (string, string, error)
		status string
		class  string
	}{
		{"messages returned", "oc_abc", fake(`{"items":[{"text":"hi"}]}`, "", nil), "ok", ""},
		// @positive-control: a signed-out CLI must be reported as auth, never as an empty chat.
		{"signed out", "oc_abc", fake("", "Error: not logged in, run lark-cli auth login", errors.New("exit 1")), "error", "auth"},
		// Regression: message bodies mentioning auth words are data, not a signed-out CLI.
		{"message text says token expired", "oc_abc", fake(`{"items":[{"text":"my token expired, please run auth login"}]}`, "", nil), "ok", ""},
		{"auth words on stderr of a successful run", "oc_abc", fake(`{"items":[]}`, "warning: token expired soon", nil), "ok", ""},
		{"auth words only in stdout of a failed run", "oc_abc", fake(`{"text":"not logged in"}`, "chat not found", errors.New("exit 1")), "error", "upstream"},
		{"other failure", "oc_abc", fake("", "chat not found", errors.New("exit 1")), "error", "upstream"},
		{"output not json", "oc_abc", fake("plain text", "", nil), "error", "upstream"},
		{"bad chat id", "abc", fake("{}", "", nil), "error", "config"},
	}
	for _, c := range cases {
		runCLI = c.run
		e := Read(context.Background(), "lark-cli", c.chat, 20)
		if e.Status != c.status || (c.class != "" && (e.Error == nil || e.Error.Class != c.class)) {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
}

func TestArgsAreReadOnly(t *testing.T) {
	a := strings.Join(Args("oc_x", 5), " ")
	for _, want := range []string{"+chat-messages-list", "--chat-id oc_x", "--page-size 5", "--as user"} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q in %s", want, a)
		}
	}
}

func TestDescribe(t *testing.T) {
	var out bytes.Buffer
	if run([]string{"--describe"}, &out) != 0 || !json.Valid(out.Bytes()) {
		t.Fatalf("--describe must print JSON: %s", out.String())
	}
	out.Reset()
	if code := run([]string{"--chat-id", "oc_x", "--limit", "99"}, &out); code != 2 {
		t.Fatalf("limit above the max exits 2, got %d", code)
	}
}

func TestRunDefaultsToLarkCLI(t *testing.T) {
	orig := runCLI
	defer func() { runCLI = orig }()
	t.Setenv("FACTS_LARK_CLI", "")
	var bin string
	runCLI = func(_ context.Context, b string, _ []string) (string, string, error) { bin = b; return `[]`, "", nil }
	var out bytes.Buffer
	if code := run([]string{"--chat-id", "oc_x"}, &out); code != 0 || bin != "lark-cli" {
		t.Fatalf("code %d bin %q: %s", code, bin, out.String())
	}
	if code := run([]string{"--no-such-flag"}, &out); code != 2 {
		t.Fatalf("unknown flag exits 2, got %d", code)
	}
}
