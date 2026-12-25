package store

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// An older file has lost durable edits. That is written in the commit that gives it
// the new site, because the counter reaches the recorded one again with the next
// edits, and then nothing shows it any more. A new boot alone takes nothing away.
func TestAnOlderFileIsNotWhole(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, sql, boot string
		recorded        int64
		site, whole     bool
	}{
		{"nothing is new", ``, testBoot, 2, false, true},
		{"a new boot", ``, "another boot", 0, true, true},
		{"the counter is below the recorded one", ``, testBoot, 3, true, false},
		{"another inode", `UPDATE liken_copy SET inode = inode + 1`, testBoot, 2, true, false},
		{"another inode after a new boot", `UPDATE liken_copy SET inode = inode + 1`, "another boot", 0, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'y')`)
			if err := s.Update(func(tx replica.Tx) error {
				state, err := tx.State()
				state.Whole = true
				if err != nil {
					return err
				}
				return tx.SetState(state)
			}); err != nil {
				t.Fatal(err)
			}
			if c.sql != "" {
				must(t, p, c.sql)
			}
			s, err := Open(t.Context(), Options{Dir: dir, BootID: c.boot, Recorded: c.recorded})
			if err != nil {
				t.Fatal(err)
			}
			site := s.HasNewSite()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			// The agent ended here, and programs went on.
			must(t, p, `INSERT INTO t VALUES ('three', 'z'), ('four', 'z')`)
			if s, err = Open(t.Context(), Options{Dir: dir, BootID: c.boot, Recorded: c.recorded}); err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if state, err := s.state(); err != nil || state.Whole != c.whole || site != c.site || s.HasNewSite() {
				t.Errorf("new site %t, whole %t, then new site %t, and the error %v", site, state.Whole, s.HasNewSite(), err)
			}
		})
	}
}
