package main

import (
	"bytes"
	"strings"
	"testing"
)

func sample() ([]entry, []snapshot) {
	first := row{Key: "a", Site: 11, N: 1, Value: "one"}
	last := row{Key: "a", Site: 12, N: 4, Value: "two"}
	lost := row{Key: "b", Site: 13, N: 2, Dead: true}
	log := []entry{{Kind: "commit", Row: first}, {Kind: "ack", Row: first, Durable: 1},
		{Kind: "commit", Row: last, Parent: first}, {Kind: "commit", Row: lost}, {Kind: "ack", Row: lost, Durable: 2, Overwritten: []conflict{{Table: "edits", Key: []string{"b"}}}}}
	copy := func(name string) snapshot {
		return snapshot{Node: name, Rows: map[string]row{"a": last}, Followed: map[string]row{"a": last}, Lost: []row{lost}, Seq: 5, Cursor: 5}
	}
	return log, []snapshot{copy("node-1"), copy("node-2")}
}

func addImported(copies []snapshot, numbers ...int) {
	for _, s := range copies {
		for _, i := range numbers {
			r := row{Key: importKey("import-c", i), Site: 11, N: int64(i), Value: importValue}
			s.Rows[r.Key], s.Followed[r.Key] = r, r
		}
	}
}

func changeImported(copies []snapshot, change func(*row)) {
	for _, s := range copies {
		r := s.Rows["import-c-1"]
		change(&r)
		s.Rows[r.Key], s.Followed[r.Key] = r, r
	}
}

func TestChecks(t *testing.T) {
	for _, tc := range []struct {
		name, failure string
		plant         func([]entry, []snapshot)
	}{
		{"descendant and lost record", "", func([]entry, []snapshot) {}},
		{"diverged", "agreement", func(_ []entry, s []snapshot) { delete(s[1].Rows, "a") }},
		{"durable vanished", "durability", func(l []entry, _ []snapshot) { l[2].Parent = row{} }},
		{"lost vanished", "durability", func(_ []entry, s []snapshot) { s[0].Lost = nil; s[1].Lost = nil }},
		{"same stamp wrong value", "authorship", func(_ []entry, s []snapshot) { v := s[0].Rows["a"]; v.Value = "three"; s[0].Rows["a"] = v }},
		{"invented tombstone", "authorship", func(_ []entry, s []snapshot) { s[0].Rows["x"] = row{Key: "x", Dead: true} }},
		{"imported", "", func(_ []entry, s []snapshot) { addImported(s, 0, 1, 2) }},
		{"damaged import", "authorship", func(_ []entry, s []snapshot) {
			addImported(s, 0, 1)
			changeImported(s, func(r *row) { r.Value = "1" + importValue[1:] })
		}},
		{"row of an import gone everywhere", "authorship", func(_ []entry, s []snapshot) { addImported(s, 0, 2) }},
		{"import of two sites", "authorship", func(_ []entry, s []snapshot) {
			addImported(s, 0, 1)
			changeImported(s, func(r *row) { r.Site++ })
		}},
		{"missed update", "follower", func(_ []entry, s []snapshot) { delete(s[0].Followed, "a") }},
		{"stale cursor", "follower", func(_ []entry, s []snapshot) { s[0].Cursor-- }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, s := sample()
			tc.plant(l, s)
			var out bytes.Buffer
			err := check(&out, l, s)
			if (err == nil) != (tc.failure == "") || strings.Count(out.String(), "\n") != 4 || !strings.Contains(out.String(), map[bool]string{true: "PASS", false: "FAIL " + tc.failure}[tc.failure == ""]) {
				t.Fatalf("check returned %v\n%s", err, &out)
			}
		})
	}
}
