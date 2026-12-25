package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// A check that did not reach its end says nothing, and the copy can have a broken
// index all the while. So the table has its next check within a minute. But a check
// can be what ends the agent, for example when it needs too much memory, and then
// the copy would never come up. So the third one in a row is the last until the next
// turn of the table.
//
// The number is on the disk before the check begins.
type cutCheck struct {
	Table string `json:"table"`
	Times int    `json:"times"` // how many checks of the table began and did not end
}

const mostCutChecks = 3

var errCutChecks = errors.New("each check of the table was cut off")

func (s state) cutCheckFile(u uid) string { return filepath.Join(s.saved(), u.String()+".check") }

// beginCheck counts a check that begins now. The error is errCutChecks when none may.
func (s state) beginCheck(u uid, table string) (times int, err error) {
	c := cutCheck{}
	if data, err := os.ReadFile(s.cutCheckFile(u)); err == nil {
		json.Unmarshal(data, &c) // A file that nobody can read counts as none.
	}
	if c.Table != table {
		c = cutCheck{Table: table}
	}
	if c.Times >= mostCutChecks {
		return c.Times, errCutChecks
	}
	c.Times++
	data, err := json.Marshal(c)
	if err == nil {
		err = replaceFile(s.cutCheckFile(u), data)
	}
	if err != nil {
		slog.Warn("Checking a table without a note of it", "databaseUID", u, "error", err)
	}
	return c.Times, nil
}

func (s state) endCheck(u uid) { os.Remove(s.cutCheckFile(u)) }

// notChecked tells a person about a table that has to wait for its next turn.
func (d *database) notChecked(table string, cause error) {
	d.warn("IndexesNotChecked", fmt.Sprintf("The checks of the table %q and its indexes did not reach their end: %d in a row. The next one is in about a day, and until then nobody looks for damage in its indexes. A query that uses a damaged index can miss rows. "+
		"Look whether the agent has enough memory, and check the disk of the node. The last error: %s", table, mostCutChecks, firstLetters(cause.Error(), 300)))
}
