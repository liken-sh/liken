package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// TestALostEditUnderALaterOneOfItsCopy has an edit with the number 5 of the site 7 that
// lost, and the row that is there now.
func TestALostEditUnderALaterOneOfItsCopy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		site       int64
		from, last int64 // the edits of the version itself
		past       string
		at         int64
		superseded bool
	}{
		{"the row was built on the edit", 7, 9, 9, "7 3 5;8 1 1;", 1, true},
		{"the version covers the edit", 7, 4, 9, "", 1, true},
		{"the row never saw the edit", 7, 9, 9, "7 1 4;8 5 5;", 1, false},
		{"another copy wrote the row", 8, 9, 9, "7 3 5;", 1, false},
		{"the row was damaged", 7, 4, 9, "", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			dir, c := w.copy(lostRecord(1, 1766580000123, `["film-1"]`, 0, `{"position":7}`, 7, "LostToLaterEdit") +
				lostRecord(2, 1766580000124, `["film-2"]`, 0, `{"position":7}`, 7, "LostToLaterEdit"))
			theRowIs(t, c, "film-1", fmt.Sprintf("liken_site = %d, liken_lo = %d, liken_n = %d, liken_past = '%s', liken_at = %d", tc.site, tc.from, tc.last, tc.past, tc.at))
			w.keeper("node-1", true, dir)
			table, _, err := w.run("", "lost", "progress")
			check(t, err)
			lines := strings.Split(table, "\n")
			hint := slices.IndexFunc(lines, func(l string) bool { return strings.HasSuffix(l, supersededHint) })
			if hint == 1 != tc.superseded || strings.HasSuffix(lines[0], "NOTE") != tc.superseded {
				t.Errorf("the table is\n%s", table)
			}
			list, _, err := w.run("", "lost", "progress", "-o", "json")
			check(t, err)
			if got := strings.Count(list, `"probablySuperseded": true`); got == 1 != tc.superseded {
				t.Errorf("the JSON is\n%s", list)
			}
		})
	}
}

// theRowIs writes a row as a program, and then changes its version.
func theRowIs(t *testing.T, c *sqlite3.Conn, id, version string) {
	t.Helper()
	check(t, c.Exec(fmt.Sprintf(`INSERT INTO plays(id) VALUES ('%s'); UPDATE liken_sync_plays SET %s WHERE id = '%s';`, id, version, id)))
}
