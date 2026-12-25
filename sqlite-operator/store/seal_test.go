package store

import (
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A row that no agent sealed has no checksum, and a bit that says "sealed"
// does not make it a sealed row. A sealed row that lost its checksum is
// damaged, and not one that waits for its seal.
func TestASealedRowNeedsItsChecksum(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, damage   string
		sealed         bool // before the damage
		damaged, taken bool // the row, by the scrub and by Salvage
	}{
		{"not sealed", `SELECT 1`, false, false, true},
		{"marked as sealed", `UPDATE liken_sync_t SET liken_sealed = 1`, false, true, false},
		{"marked as sealed, with a leaf", `UPDATE liken_sync_t SET liken_sealed = 1, liken_leaf = 7`, false, true, false},
		{"sealed", `SELECT 1`, true, false, true},
		{"sealed, and then zeros", `UPDATE liken_sync_t SET liken_sum = zeroblob(16)`, true, true, false},
		{"sealed, and then nothing", `UPDATE liken_sync_t SET liken_sum = NULL`, true, true, false},
		{"sealed, and then shorter", `UPDATE liken_sync_t SET liken_sum = substr(liken_sum, 1, 15)`, true, true, false},
		{"sealed, and then longer", `UPDATE liken_sync_t SET liken_sum = CAST(liken_sum || x'00' AS BLOB)`, true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
			if c.sealed {
				sealAll(t, s)
			}
			must(t, p, c.damage)
			row := changes(t, s, 0)[0]
			if want := c.sealed || c.damaged; row.Sealed != want {
				t.Errorf("sealed is %t", row.Sealed)
			}
			if !c.sealed && row.Sum != (replica.Sum{}) {
				t.Errorf("a row that was never sealed has the checksum %x", row.Sum)
			}
			if err := setAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			must(t, p, `UPDATE liken_state SET whole = 1`)
			logic, err := replica.Open(s, 1, replica.Config{NewSite: NewSite})
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := logic.Scrub(today()*24*60*60*1000, 10)
			if err != nil {
				t.Fatal(err)
			}
			if doubtful := len(out.Alerts) == 1 && out.Alerts[0].Kind == replica.AlertDoubtful; doubtful != c.damaged {
				t.Errorf("the scrub gave the alerts %+v", out.Alerts)
			}
			// The scrub keeps the contents of a damaged row, with a right checksum.
			row = changes(t, s, 0)[0]
			if right := row.Sealed && row.Sum == row.Row.Sum(); row.Version.Doubtful() != c.damaged || c.damaged && !right {
				t.Errorf("after the scrub the row is %+v", row)
			}
			if state, err := s.state(); err != nil || c.damaged && state.Whole {
				t.Errorf("after the scrub the state is %+v, with the error %v", state, err)
			}
			found, err := Salvage(t.Context(), aside, openStore(t, t.TempDir(), small))
			if err != nil || (found.Rows == 1) != c.taken {
				t.Errorf("Salvage gave %+v and the error %v", found, err)
			}
		})
	}
}

// Only a sealed row is in the tree of fingerprints.
func TestARowWithoutASealIsNotInTheTree(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	key := changes(t, s, 0)[0].Key
	inTree := func() (n int) {
		if err := s.View(func(tx replica.Tx) error {
			if err := tx.Sums(func(uint16, replica.Sum) { n++ }); err != nil {
				return err
			}
			return tx.Leaf(key.Leaf(), func(replica.Listed) bool { n++; return true })
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := inTree(); n != 0 {
		t.Errorf("before the seal, the row is there %d times", n)
	}
	sealAll(t, s)
	if n := inTree(); n != 2 {
		t.Errorf("after the seal, the row is there %d times, want once in each list", n)
	}
}

// The scrub finds a number that no leaf has. Until the repair, the row is in
// neither of the two lists. In only one of them, it would make each comparison
// with a peer find the same difference.
func TestALeafNumberThatIsTooLargeIsDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, bit := range []int{16, 20, 40, 62, 63} {
		t.Run(fmt.Sprint(bit), func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
			sealAll(t, s)
			must(t, p, fmt.Sprintf(`UPDATE liken_sync_t SET liken_leaf = liken_leaf | (1 << %d)`, bit))
			row := changes(t, s, 0)[0]
			if row.Leaf == row.Key.Leaf() {
				t.Error("the row looks as if it were in its leaf")
			}
			listed := 0
			if err := s.View(func(tx replica.Tx) error {
				if err := tx.Sums(func(uint16, replica.Sum) { listed++ }); err != nil {
					return err
				}
				return tx.Leaf(row.Key.Leaf(), func(replica.Listed) bool { listed++; return true })
			}); err != nil {
				t.Fatal(err)
			}
			if listed != 0 {
				t.Errorf("the row is in %d of the two lists", listed)
			}
		})
	}
}

// The scrub corrects a damaged leaf number of a sealed row with another seal.
func TestASealOfASealedRowCorrectsItsLeaf(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
	var before replica.Change
	seal := func() error {
		return s.Update(func(tx replica.Tx) error {
			change, _, err := tx.Row(replica.Key{Table: "t", Values: []replica.Value{{Type: replica.Text, Bytes: []byte("one")}}})
			if err != nil {
				return err
			}
			before = change
			return tx.Seal(change.Key, change.Seq, change.Row.Sum())
		})
	}
	if err := seal(); err != nil {
		t.Fatal(err)
	}
	must(t, p, `UPDATE liken_sync_t SET liken_leaf = (liken_leaf + 1) % 65536`)
	if err := seal(); err != nil {
		t.Fatal(err)
	}
	if !before.Sealed || before.Leaf == before.Key.Leaf() {
		t.Errorf("the second seal got the row %+v, want a sealed one with a wrong leaf", before)
	}
	if err := s.View(func(tx replica.Tx) error {
		after, found, err := tx.Row(before.Key)
		if !found || !after.Sealed || after.Leaf != after.Key.Leaf() || after.Sum != after.Row.Sum() || after.Seq != before.Seq {
			t.Errorf("the row is %+v", after)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
