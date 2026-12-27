// Read exact Git blobs without checking out or executing either revision.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"

	impact "github.com/wjyfelen/ai-dev-harness/internal/checks/knowledge_impact_check"
)

func read(ref string) (impact.Snapshot, error) {
	if !regexp.MustCompile("^[0-9a-f]{40}$").MatchString(ref) {
		return nil, fmt.Errorf("invalid revision")
	}
	tree, err := exec.Command("git", "ls-tree", "-rz", ref).Output()
	if err != nil {
		return nil, err
	}
	var input bytes.Buffer
	var paths []string
	for _, row := range bytes.Split(tree, []byte{0}) {
		if len(row) == 0 {
			continue
		}
		meta, p, _ := strings.Cut(string(row), "\t")
		if !impact.Relevant(p) {
			continue
		}
		fields := strings.Fields(meta)
		if fields[0] != "100644" && fields[0] != "100755" {
			return nil, fmt.Errorf("nonregular document")
		}
		paths = append(paths, p)
		fmt.Fprintln(&input, fields[2])
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Stdin = &input
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	reader := bufio.NewReader(bytes.NewReader(data))
	s := impact.Snapshot{}
	for _, p := range paths {
		var id, kind string
		var n int
		if _, err := fmt.Fscanf(reader, "%s %s %d\n", &id, &kind, &n); err != nil || kind != "blob" || n < 0 {
			return nil, fmt.Errorf("invalid Git batch")
		}
		b := make([]byte, n+1)
		if _, err := io.ReadFull(reader, b); err != nil {
			return nil, err
		}
		d, err := impact.ReadDocument(p, id, string(b[:n]))
		if err != nil {
			return nil, err
		}
		s[p] = d
	}
	return s, nil
}

func run() error {
	old, err := read(os.Args[1])
	if err != nil {
		return err
	}
	cur, err := read(os.Args[2])
	if err != nil {
		return err
	}
	var mapped []string
	if err := json.NewDecoder(os.Stdin).Decode(&mapped); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(impact.Compare(old, cur, mapped))
}
func main() {
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
