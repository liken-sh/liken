package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
)

// A stamp alone would bless a flipped bit or two values with one stamp.
type row struct {
	Key         string
	Site, N, At int64
	Dead        bool
	Value       string
	Extra       int
}
type snapshot struct {
	Node           string
	Rows, Followed map[string]row
	Lost           []row
	Seq, Cursor    int64
}

var errViolation = errors.New("copy checks failed")

func check(out io.Writer, log []entry, copies []snapshot) error {
	if len(copies) < 2 {
		return errors.New("need snapshots from at least two nodes")
	}
	// The account retains the parent read under the write lock even after
	// the eighth site change evicts it from the bounded shadow history.
	parents := make(map[row]row)
	durable := make(map[row]bool)
	for _, e := range log {
		switch e.Kind {
		case "intent", "commit":
			parents[e.Row] = e.Parent
		case "ack":
			durable[e.Row] = true
		}
	}
	seen := make(map[row]bool)
	nodes := make(map[string]bool)
	var agreement, authorship, follower, missing string
	for _, s := range copies {
		if nodes[s.Node] || s.Node == "" {
			return fmt.Errorf("duplicate or empty node %q", s.Node)
		}
		nodes[s.Node] = true
		if !maps.Equal(copies[0].Rows, s.Rows) {
			agreement = fmt.Sprintf("%s and %s differ at %q", copies[0].Node, s.Node, difference(copies[0].Rows, s.Rows))
		}
		if s.Seq != s.Cursor || !maps.Equal(s.Rows, s.Followed) {
			follower = fmt.Sprintf("%s read through %d of %d, first difference %q", s.Node, s.Cursor, s.Seq, difference(s.Rows, s.Followed))
		}
		unaccounted, fromImports := 0, imports{}
		for _, r := range s.Rows {
			if _, ok := parents[r]; !ok && !fromImports.take(r) {
				unaccounted++
				authorship = fmt.Sprintf("%s has %d unaccounted rows, such as %+v", s.Node, unaccounted, r)
			}
		}
		if problem := fromImports.problem(); problem != "" && unaccounted == 0 {
			authorship = fmt.Sprintf("%s has only %s", s.Node, problem)
		}
		for _, r := range append(slices.Collect(maps.Values(s.Rows)), s.Lost...) {
			for r.Key != "" && !seen[r] {
				seen[r] = true
				next := parents[r]
				if next.Key != r.Key {
					break
				}
				r = next
			}
		}
	}
	for r := range durable {
		if !seen[r] {
			missing = fmt.Sprintf("no copy accounts for %+v", r)
			break
		}
	}
	if len(durable) == 0 {
		missing = "no durable reply recorded"
	}
	failed := false
	for _, c := range []struct{ name, problem string }{{"agreement", agreement}, {"durability", missing}, {"authorship", authorship}, {"follower", follower}} {
		if c.problem != "" {
			fmt.Fprintln(out, "FAIL", c.name, c.problem)
			failed = true
		} else {
			fmt.Fprintln(out, "PASS", c.name)
		}
	}
	if failed {
		return errViolation
	}
	return nil
}

func difference(a, b map[string]row) string {
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if a[k] != b[k] {
			return k
		}
	}
	for _, k := range slices.Sorted(maps.Keys(b)) {
		if a[k] != b[k] {
			return k
		}
	}
	return ""
}
