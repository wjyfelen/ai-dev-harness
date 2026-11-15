package envelope

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestCodesAndPrint(t *testing.T) {
	cases := []struct {
		e    Envelope
		code int
	}{
		{OK(map[string]any{"n": 1}), 0},
		// @positive-control: a blocked request must exit 1, distinct from success and from a broken tool.
		{Blocked("write statement", "use the change process"), 1},
		{Fail("auth", "signed out", "sign in"), 2},
	}
	for _, c := range cases {
		var out bytes.Buffer
		if got := Print(&out, c.e); got != c.code || !json.Valid(out.Bytes()) {
			t.Errorf("%s: code %d, output %s", c.e.Status, got, out.String())
		}
	}
	if b := Blocked("x"); b.Error.Class != "unsafe" {
		t.Errorf("blocked is class unsafe: %+v", b)
	}
}
