// Command lark-messages is an example atomic fact tool: read the latest
// messages of one Feishu / Lark group through lark-cli. It only reads.
//
//	go run ./examples/facts/lark-messages --chat-id oc_xxx --limit 20
//
// lark-cli must already be signed in as the operator (lark-cli auth login).
// When it is not, the tool says so with error.class=auth instead of returning
// an empty list: "no messages" and "could not read" must never look the same.
package main

import (
	"bytes"
	"context"
	"encoding/json"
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
	defaultLimit = 20
	maxLimit     = 50
	timeout      = 30 * time.Second
)

var describe = map[string]any{
	"tool":      "lark-messages",
	"purpose":   "read the latest messages of one group chat, newest first",
	"read_only": true,
	"usage":     "lark-messages --chat-id oc_xxx [--limit N]",
	"params": map[string]any{
		"--chat-id": "group chat id, starts with oc_",
		"--limit":   fmt.Sprintf("number of messages; default %d, max %d", defaultLimit, maxLimit),
	},
	"config": map[string]any{"FACTS_LARK_CLI": "lark-cli executable; default lark-cli on PATH"},
	"response": map[string]any{
		"ok":    "result: {chat_id, messages} where messages is lark-cli's JSON as returned",
		"error": "error.class=config | auth | timeout | upstream",
	},
}

var (
	chatID  = regexp.MustCompile(`^oc_[A-Za-z0-9]+$`)
	authErr = regexp.MustCompile(`(?i)not logged in|login required|token (has )?expired|unauthori[sz]ed|auth login`)
)

// Args builds the lark-cli arguments for one read.
func Args(chat string, limit int) []string {
	return []string{"im", "+chat-messages-list", "--as", "user", "--format", "json", "--no-reactions",
		"--chat-id", chat, "--order", "desc", "--page-size", fmt.Sprint(limit)}
}

// runCLI runs lark-cli; replaced in tests.
var runCLI = func(ctx context.Context, bin string, args []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// Read is the whole tool minus flag parsing.
func Read(ctx context.Context, bin, chat string, limit int) envelope.Envelope {
	switch {
	case !chatID.MatchString(chat):
		return envelope.Fail("config", "--chat-id must look like oc_xxx", "copy the group id from lark-cli im +chat-search")
	case limit < 1 || limit > maxLimit:
		return envelope.Fail("config", fmt.Sprintf("--limit must be 1..%d", maxLimit), "lower --limit")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, stderr, err := runCLI(ctx, bin, Args(chat, limit))
	if ctx.Err() != nil {
		return envelope.Fail("timeout", "lark-cli did not answer within "+timeout.String(), "retry once; if it persists check the network")
	}
	if err != nil {
		// Only a failed command's stderr can mean signed out: stdout carries message
		// bodies, and a chat message saying "token expired" is data, not an auth failure.
		if authErr.MatchString(stderr) {
			return envelope.Fail("auth", "lark-cli is not signed in", "the operator runs lark-cli auth login --as user, then retry")
		}
		return envelope.Fail("upstream", strings.TrimSpace(stderr), "check lark-cli and the chat id; this is not an empty chat")
	}
	var msgs any
	if json.Unmarshal([]byte(out), &msgs) != nil {
		return envelope.Fail("upstream", "lark-cli output is not JSON", "upgrade lark-cli or check --format json support")
	}
	return envelope.OK(map[string]any{"chat_id": chat, "messages": msgs})
}

func run(args []string, stdout io.Writer) int {
	fs := flag.NewFlagSet("lark-messages", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	chat := fs.String("chat-id", "", "")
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
	bin := os.Getenv("FACTS_LARK_CLI")
	if bin == "" {
		bin = "lark-cli"
	}
	return envelope.Print(stdout, Read(context.Background(), bin, *chat, *limit))
}

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }
