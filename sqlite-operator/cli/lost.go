package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

// lostEdit is one record of liken_lost, without what two copies can say
// differently: the day and the reason of the first loss that a copy noticed.
type lostEdit struct {
	At                   int64
	Table, Key, Contents string
	Dead                 bool
	Site                 string
	N                    int64
	// Doubtful is whether the contents are what a damaged row had. At is then when a
	// copy found that, because nobody knows when the row was edited.
	Doubtful bool
	// Unreadable is the checksum of a record that is damaged. The copy keeps only
	// its table and, in At, the day on which the damage was found.
	Unreadable string
}

const (
	lostRecords = `SELECT at, table_name, key, contents, dead, CAST(site AS TEXT), n, reason, hex(sum) FROM liken_lost`
	// A copy gets a new site at each boot of its node. This table has all of
	// them, so it tells which node made an edit.
	ownSites = `SELECT CAST(site AS TEXT) FROM liken_sites`
	// lostUnreadable is replica.LostUnreadable. The image of the CLI is built
	// without that package.
	lostUnreadable = "LostUnreadable"
)

// lostEdits is what the copies together say.
type lostEdits struct {
	reasons map[lostEdit]string
	nodes   map[string]string // by site
	read    map[string]bool   // the checksums of the records that a copy can read
	// superseded has the edits that get supersededHint.
	superseded map[edit]bool
}

func runLost(ctx context.Context, c *cluster, o options, stdout io.Writer) error {
	uid, err := c.uidOf(ctx, o.Database)
	if err != nil {
		return err
	}
	found := lostEdits{map[lostEdit]string{}, map[string]string{}, map[string]bool{}, map[edit]bool{}}
	if o.Node != "" {
		at, err := c.placeOf(ctx, uid, o.Node)
		if err != nil {
			return err
		}
		if err := found.add(ctx, c, at); err != nil {
			return err
		}
		return found.print(o.Output, stdout)
	}
	unread, err := found.addKeepers(ctx, c, uid)
	if err != nil {
		return err
	}
	for _, node := range slices.Sorted(maps.Keys(unread)) {
		fmt.Fprintf(c.stderr, "Did not read the copy of the node %s: %s\n", node, unread[node])
	}
	return found.print(o.Output, stdout)
}

// addKeepers reads every keeper that is ready. It gives the reason for each
// other node with a copy, and an error when it could read none.
func (l *lostEdits) addKeepers(ctx context.Context, c *cluster, uid string) (unread map[string]string, err error) {
	keepers, err := c.keepers(ctx, uid)
	if err != nil {
		return nil, err
	}
	unread = map[string]string{}
	nodes, err := nodesWithCopies(ctx, c.dynamic, c.namespace, uid)
	if err != nil {
		fmt.Fprintf(c.stderr, "The nodes without a keeper are unknown: %v\n", err)
	}
	for _, node := range nodes {
		unread[node] = "it has no keeper. Read it with --node " + node
	}
	read := map[string]bool{}
	var failed []error
	for _, p := range keepers {
		node := p.Spec.NodeName
		if read[node] {
			continue // The keepers of two placements share the copy.
		}
		if !podReady(p) {
			unread[node] = fmt.Sprintf("its keeper %s is not ready", p.Name)
			continue
		}
		if err := l.add(ctx, c, inKeeper(p)); err != nil {
			unread[node] = err.Error()
			failed = append(failed, err)
			continue
		}
		read[node] = true
		delete(unread, node)
	}
	switch {
	case len(read) > 0:
		return unread, nil
	case len(failed) > 0:
		return nil, errors.Join(failed...)
	}
	return nil, noKeeper(c.namespace, uid)
}

func (l *lostEdits) add(ctx context.Context, c *cluster, at place) error {
	var records, sites rows
	if err := c.query(ctx, at, reads.Request{Query: lostRecords}, &records); err != nil {
		return err
	}
	if err := c.query(ctx, at, reads.Request{Query: ownSites}, &sites); err != nil {
		return err
	}
	for _, row := range sites.all {
		l.nodes[row[0]] = at.Node
	}
	tables := map[string]bool{}
	for _, r := range records.all {
		if len(r) != 9 {
			return fmt.Errorf("the pod %s sent a lost edit with %d values", at.Pod, len(r))
		}
		when, e1 := strconv.ParseInt(r[0], 10, 64)
		n, e2 := strconv.ParseInt(r[6], 10, 64)
		if err := errors.Join(e1, e2); err != nil {
			return fmt.Errorf("reading a lost edit of the pod %s: %w", at.Pod, err)
		}
		if r[7] == lostUnreadable {
			l.reasons[lostEdit{At: when, Table: r[1], Unreadable: r[8]}] = r[7]
			continue
		}
		l.read[r[8]], tables[r[1]] = true, true
		doubtful := when < 0 // The core counts the time of such a version down.
		if doubtful {
			when = -when
		}
		l.reasons[lostEdit{At: when, Doubtful: doubtful, Table: r[1], Key: r[2], Contents: r[3], Dead: r[4] != "0", Site: r[5], N: n}] = r[7]
	}
	return l.findSuperseded(ctx, c, at, tables)
}

// rows is a printer that keeps the text of each value.
type rows struct{ all [][]string }

func (r *rows) columns([]string) error { return nil }
func (r *rows) end() error             { return nil }
func (r *rows) row(values []json.RawMessage) error {
	texts := make([]string, len(values))
	for i, value := range values {
		text, _, err := reads.Text(value)
		if err != nil {
			return err
		}
		texts[i] = text
	}
	r.all = append(r.all, texts)
	return nil
}

// print lists the oldest edit first.
func (l *lostEdits) print(output string, stdout io.Writer) error {
	// What one copy cannot read, another one can have.
	maps.DeleteFunc(l.reasons, func(e lostEdit, _ string) bool { return l.read[e.Unreadable] })
	edits := slices.SortedFunc(maps.Keys(l.reasons), func(a, b lostEdit) int {
		return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.Table, b.Table), strings.Compare(a.Key, b.Key),
			strings.Compare(a.Site, b.Site), cmp.Compare(a.N, b.N), strings.Compare(a.Contents, b.Contents), strings.Compare(a.Unreadable, b.Unreadable))
	})
	if output == "json" {
		return l.printJSON(edits, stdout)
	}
	tabs := newTabs(stdout)
	head := "EDITED\tTABLE\tKEY\tNODE\tREASON\tCONTENTS"
	if len(l.superseded) > 0 {
		head += "\tNOTE"
	}
	fmt.Fprintln(tabs, head)
	for _, e := range edits {
		if e.Unreadable != "" {
			table := cmp.Or(inCell(e.Table), "unknown")
			fmt.Fprintln(tabs, strings.Join([]string{"unknown", table, "unknown", "unknown", l.reasons[e], "damaged, found on " + foundOn(e)}, "\t"))
			continue
		}
		node, known := l.nodes[e.Site]
		if !known {
			node = "site " + e.Site
		}
		contents := e.Contents
		if e.Dead {
			contents = "deleted"
		}
		if e.Doubtful {
			contents = "damaged, " + contents
		}
		cells := []string{edited(e), inCell(e.Table), inCell(e.Key), node, inCell(l.reasons[e]), inCell(contents)}
		if l.superseded[e.edit()] {
			cells = append(cells, supersededHint)
		}
		fmt.Fprintln(tabs, strings.Join(cells, "\t"))
	}
	return tabs.Flush()
}

func edited(e lostEdit) string {
	return time.UnixMilli(e.At).UTC().Format("2006-01-02T15:04:05.000Z")
}

// foundOn is the day on which a copy found that it cannot read a record.
func foundOn(e lostEdit) string { return time.UnixMilli(e.At).UTC().Format(time.DateOnly) }

func (l *lostEdits) printJSON(edits []lostEdit, stdout io.Writer) error {
	type record struct {
		Edited   string          `json:"edited,omitempty"` // not of contents that were damaged
		Table    string          `json:"table"`
		Key      json.RawMessage `json:"key,omitempty"`
		Node     string          `json:"node,omitempty"` // only when a copy that was read names it
		Site     string          `json:"site,omitempty"` // a JSON number cannot hold it
		Reason   string          `json:"reason"`
		Deleted  *bool           `json:"deleted,omitempty"`
		Contents json.RawMessage `json:"contents,omitempty"`
		Damaged  bool            `json:"damaged,omitempty"`
		Found    string          `json:"found,omitempty"` // when a copy found the damage: of a record that nobody can read, the day
		// ProbablySuperseded is what supersededHint says.
		ProbablySuperseded bool `json:"probablySuperseded,omitempty"`
	}
	list := make([]record, len(edits))
	for i, e := range edits {
		if e.Unreadable != "" {
			list[i] = record{Table: e.Table, Reason: l.reasons[e], Found: foundOn(e)}
			continue
		}
		list[i] = record{edited(e), e.Table, asJSON(e.Key), l.nodes[e.Site], e.Site, l.reasons[e], &e.Dead, asJSON(e.Contents), e.Doubtful, "", l.superseded[e.edit()]}
		if e.Doubtful {
			list[i].Edited, list[i].Found = "", edited(e)
		}
	}
	out := json.NewEncoder(stdout)
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	return out.Encode(list)
}

// asJSON passes on the JSON of a record. A record that a program damaged can
// have something else there, and is then a string.
func asJSON(text string) json.RawMessage {
	if json.Valid([]byte(text)) {
		return json.RawMessage(text)
	}
	return reads.Value(text)
}
