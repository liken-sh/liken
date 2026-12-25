package store

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// One bit flips in the key of a row in the table of the program. The shadow
// row has the true key, so the true row comes back from a peer. The row with
// the wrong key has no version, and nothing looks for it.
func TestABitInTheKeyOfATableIsRepaired(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b", "c")
	p.exec("a", `INSERT INTO t VALUES ('one', 'x')`)
	p.deliver()
	p.round()
	p.damage("a", `UPDATE t SET k = 'onf' WHERE k = 'one'`)
	for range 5 {
		p.round()
	}
	if got := p.n["a"].alerts[replica.AlertStray]; got != 1 {
		t.Errorf("got %d alerts about a row with no version, want 1", got)
	}
	if err := p.n["a"].store.Check(); err != nil {
		t.Errorf("the check of the file: %v", err)
	}
	if a, b := p.rows("a"), p.rows("b"); a != b {
		t.Errorf("after five rounds the damaged node shows %q and its peers %q", a, b)
		t.Logf("equal fingerprints: %v, alerts %v", p.n["a"].copy.Root() == p.n["b"].copy.Root(), p.n["a"].alerts)
	}
}

// A program asks about an edit whose lost record is damaged. The answer cannot
// name the edit, so it says that it is incomplete.
func TestAnAnswerCountsADamagedLostRecord(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b", "c")
	from, err := p.n["a"].store.state()
	p.must(err)
	p.exec("a", `INSERT INTO t VALUES ('one', 'x')`)
	through, err := p.n["a"].store.state()
	p.must(err)
	p.now++
	p.exec("b", `INSERT INTO t VALUES ('one', 'y')`)
	p.deliver()
	p.round()
	p.must(p.restart("a", "boot")) // the agent forgets which edits lost
	p.damage("a", `UPDATE liken_lost SET row = zeroblob(length(row))`)
	p.take("a")(p.n["a"].copy.Wait(p.now, 1, from.Site, from.Seq, through.Seq))
	p.deliver()
	got := p.n["a"].answers
	if len(got) != 1 || got[0].Err != nil || got[0].Unnamed != 1 {
		t.Errorf("got the answers %+v, want one with an edit that it does not name", got)
	}
}

// One bit flips in the site of the copy. The next edits have a site that the
// copy does not know as its own, so a push passes over them.
func TestABitInTheSiteHidesNoEdit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, bit := range []int{5, 63} {
		p := newPair(t, "a", "b", "c")
		p.exec("a", `INSERT INTO t VALUES ('one', 'x')`)
		p.deliver()
		p.round()
		p.damage("a", `UPDATE liken_state SET site = (site | ?1) - (site & ?1)`, int64(uint64(1)<<bit))
		var from replica.State
		from, err := p.n["a"].store.state()
		p.must(err)
		p.exec("a", `INSERT INTO t VALUES ('two', 'x')`)
		p.deliver()
		st, err := p.n["a"].store.state()
		p.must(err)
		p.take("a")(p.n["a"].copy.Wait(p.now, 1, st.Site, from.Seq, st.Seq))
		p.deliver()
		safe, err := p.n["a"].copy.SafeToRemove(false)
		p.must(err)
		if got := p.n["a"].answers; len(got) > 0 && got[0].Err == nil && p.rows("b") == p.rows("c") && p.rows("b") != p.rows("a") {
			t.Errorf("bit %d: got the answer %+v and SafeToRemove %v, and no other node has the row: %q and %q", bit, got[0], safe, p.rows("a"), p.rows("b"))
		}
		for range 5 {
			p.round()
		}
		if why := p.settled(); why != "" {
			t.Errorf("bit %d: after five rounds: %.300s", bit, why)
		}
	}
}
