package knowledge_map

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

type event struct {
	Entry     string `json:"entry"`
	Hit       bool   `json:"hit"`
	Solved    bool   `json:"solved"`
	Corrected bool   `json:"corrected"`
}
type counts struct{ Total, Hits, Solved, Corrections, Misses int }

func complete(h, s, c *bool) bool { return h != nil && s != nil && c != nil }

func emit(e *registry.Env, v any) int {
	if err := json.NewEncoder(e.Stdout).Encode(v); err != nil {
		return 2
	}
	return 0
}

func feedback(e *registry.Env, mode string) (any, bool, error) {
	m, err := readManifest()
	if err != nil {
		return nil, false, err
	}
	return aggregate(e.Stdin, mode, m.Entries)
}
func aggregate(in io.Reader, mode string, entries map[string]string) (any, bool, error) {
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	result := map[string]*counts{}
	for {
		var input struct {
			Entry                  string
			Hit, Solved, Corrected *bool
		}
		err := dec.Decode(&input)
		if err == io.EOF {
			break
		}
		if err != nil || entries[input.Entry] == "" || !complete(input.Hit, input.Solved, input.Corrected) {
			return nil, false, fmt.Errorf("invalid event or unknown entry")
		}
		item := event{input.Entry, *input.Hit, *input.Solved, *input.Corrected}
		if mode == "feedback" {
			if dec.Decode(&struct{}{}) != io.EOF {
				return nil, false, fmt.Errorf("expected one event")
			}
			return item, false, nil
		}
		if result[item.Entry] == nil {
			result[item.Entry] = &counts{}
		}
		result[item.Entry].add(item)
	}
	if len(result) == 0 {
		return nil, false, fmt.Errorf("empty input")
	}
	return result, false, nil
}
func (c *counts) add(x event) {
	c.Total++
	if x.Hit {
		c.Hits++
	} else {
		c.Misses++
	}
	if x.Solved {
		c.Solved++
	}
	if x.Corrected {
		c.Corrections++
	}
}
