package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGaps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "account")
	f, err := os.Create(path)
	must(t, err)
	for _, e := range []struct {
		node, kind string
		at         int64
	}{
		{"node-1", "refused", 90}, {"node-1", "commit", 101}, {"node-1", "ack", 103}, {"node-1", "commit", 104}, {"node-1", "commit", 109},
		{"node-2", "commit", 105}, {"node-2", "refused", 106},
	} {
		must(t, json.NewEncoder(f).Encode(entry{Node: e.node, Kind: e.kind, Received: time.Unix(e.at, 0)}))
	}
	must(t, f.Close())
	for _, c := range []struct{ node, out, problem string }{
		{"node-1", "node-1\t5.000\t3\t0\n", ""},
		{"node-2", "node-2\t5.000\t1\t1\n", "refused 1 writes"},
		{"node-3", "node-3\t10.000\t0\t0\n", "made 0 commits"},
	} {
		t.Run(c.node, func(t *testing.T) {
			var out strings.Builder
			err := gaps(&out, path, "100", "110", []string{c.node})
			if out.String() != c.out {
				t.Errorf("got %q", out.String())
			}
			if (err == nil) != (c.problem == "") || err != nil && !strings.Contains(err.Error(), c.problem) {
				t.Error(err)
			}
		})
	}
}
