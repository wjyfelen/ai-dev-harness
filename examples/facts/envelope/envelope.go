// Package envelope is the output contract every atomic fact tool follows.
//
// A fact tool fetches one fact and returns; it holds no thresholds and makes
// no judgement (that belongs to the orchestration layer, see
// docs/process/tooling-layers.md). What it must do is say clearly what
// happened, so an AI caller can act on it:
//
//   - status: "ok" (fact returned), "blocked" (refused by a safety rule, e.g. a
//     write statement), "error" (the tool or its dependency failed)
//   - error.class: a stable machine-readable class ("config", "auth",
//     "timeout", "unsafe", "upstream")
//   - next_actions: what the caller should do next. "Not found" and "could not
//     look" must never look the same.
//
// Exit codes: 0 ok / 1 blocked / 2 error.
package envelope

import (
	"encoding/json"
	"io"
)

// Error is the error part of an envelope.
type Error struct {
	Class   string `json:"class"`
	Message string `json:"message"`
}

// Envelope is what a fact tool prints on stdout.
type Envelope struct {
	Status      string   `json:"status"`
	Result      any      `json:"result,omitempty"`
	Error       *Error   `json:"error,omitempty"`
	NextActions []string `json:"next_actions,omitempty"`
}

// OK wraps a result.
func OK(result any) Envelope { return Envelope{Status: "ok", Result: result} }

// Blocked reports a request refused by a safety rule.
func Blocked(msg string, next ...string) Envelope {
	return Envelope{Status: "blocked", Error: &Error{Class: "unsafe", Message: msg}, NextActions: next}
}

// Fail reports that the tool could not fetch the fact.
func Fail(class, msg string, next ...string) Envelope {
	return Envelope{Status: "error", Error: &Error{Class: class, Message: msg}, NextActions: next}
}

// Code is the exit code for an envelope.
func (e Envelope) Code() int {
	switch e.Status {
	case "ok":
		return 0
	case "blocked":
		return 1
	default:
		return 2
	}
}

// Print writes the envelope as indented JSON and returns its exit code.
func Print(w io.Writer, e Envelope) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(e)
	return e.Code()
}
