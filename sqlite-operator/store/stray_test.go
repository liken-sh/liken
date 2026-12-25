package store

import (
	"fmt"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A program that inserts rows while the scrub runs never has a row with no
// version, also in a table that a new schema just made.
func TestTheScrubSeesNoStrayOfAProgram(t *testing.T) {
	t.Parallel()
	p := newPair(t, "a", "b", "c")
	a := p.n["a"]
	p.must(a.store.Apply(t.Context(), readSchema(t, pairSchema+`CREATE TABLE u (n INTEGER NOT NULL, m TEXT NOT NULL, PRIMARY KEY (n, m));`)))
	must(t, a.program, `PRAGMA busy_timeout = 30000`)
	done := make(chan error)
	go func() {
		var err error
		for i := 0; i < 1000 && err == nil; i++ {
			err = do(a.program, `INSERT INTO t VALUES (?, 'x')`, fmt.Sprint(i))
			if err == nil {
				err = do(a.program, `INSERT INTO u VALUES (?, 'x')`, int64(i))
			}
		}
		done <- err
	}()
	for running := true; running; {
		select {
		case err := <-done:
			p.must(err)
			running = false
		default:
			out, _, err := a.copy.Scrub(p.now, 50)
			p.take("a")(out, err)
		}
	}
	for whole := false; !whole; {
		out, end, err := a.copy.Scrub(p.now, 50)
		p.take("a")(out, err)
		p.must(err)
		whole = end
	}
	if len(a.alerts) > 0 || len(p.failed) > 0 {
		t.Errorf("got the alerts %v and the errors %v, want none", a.alerts, p.failed)
	}
}

// Rows with no version on two pages and in a key of two columns all reach the
// peer.
func TestStraysOnMorePagesReachThePeer(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b", "c")
	schema := readSchema(t, pairSchema+`CREATE TABLE u (n INTEGER NOT NULL, m TEXT NOT NULL, PRIMARY KEY (n, m));`)
	for _, name := range p.names {
		p.must(p.n[name].store.Apply(t.Context(), schema))
	}
	p.damage("a", `WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < 25) INSERT INTO t SELECT n, 'x' FROM i`)
	p.damage("a", `WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < 25) INSERT INTO u SELECT n / 7, 'm' || n FROM i`)
	for range 12 {
		out, _, err := p.n["a"].copy.Scrub(p.now, 10)
		p.take("a")(out, err)
		p.deliver()
	}
	p.round()
	if why := p.settled(); why != "" {
		t.Error(why)
	}
	got := int64(0)
	p.must(each(p.n["b"].program, func(r *sqlite3.Stmt) error { got = r.ColumnInt64(0); return nil }, `SELECT (SELECT count(*) FROM t) + (SELECT count(*) FROM u)`))
	if got != 50 {
		t.Errorf("the peer has %d of the 50 rows", got)
	}
}

// BenchmarkStrays reads a page of 1,000 keys of a table with a million rows.
// One pass is 1,000 pages.
func BenchmarkStrays(b *testing.B) {
	s, err := Open(b.Context(), Options{Dir: b.TempDir(), Schema: readSchema(b, pairSchema), BootID: "boot"})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	program, err := openProgram(s.files.name())
	if err != nil {
		b.Fatal(err)
	}
	defer program.Close()
	if err := do(program, `WITH RECURSIVE i(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < 1000000)
		INSERT INTO t SELECT 'a key of a usual length ' || (n * 7919 % 1000003), 'some contents of the row' FROM i`); err != nil {
		b.Fatal(err)
	}
	for _, page := range []int{1000, 1_000_001} {
		b.Run(fmt.Sprintf("page-%d", page), func(b *testing.B) {
			var after replica.Key
			for b.Loop() {
				if err := s.View(func(tx replica.Tx) error {
					last, whole, err := tx.Strays(after, page, func(replica.Row) bool { return true })
					if after = last; whole {
						after = replica.Key{}
					}
					return err
				}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Salvage counts a row that has no version, and does not take it: nobody knows
// whether it is newer than the row of a peer.
func TestSalvageCountsAStrayAndLeavesIt(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, pairSchema)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
	sealAll(t, s)
	if _, err := p.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false); err != nil {
		t.Fatal(err)
	}
	must(t, p, `INSERT INTO t VALUES ('stray', 'y')`)
	into := openStore(t, t.TempDir(), pairSchema)
	found, err := Salvage(t.Context(), dir, into)
	if err != nil {
		t.Fatal(err)
	}
	if found.Rows != 1 || found.Seen != 2 {
		t.Errorf("got %d rows of %d keys, want 1 of 2", found.Rows, found.Seen)
	}
	if err := into.View(func(tx replica.Tx) error {
		_, whole, err := tx.Strays(replica.Key{}, 100, func(r replica.Row) bool {
			t.Errorf("the healthy copy has the row %v with no version", r.Key)
			return true
		})
		if !whole {
			t.Error("the page was not the last one")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := len(every(t, into)); got != 1 {
		t.Errorf("the healthy copy has %d rows, want 1", got)
	}
}

// The version of a peer replaces a row that has none, and the contents that
// were there stay in a lost record.
func TestAPeerReplacesAStray(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b", "c")
	p.damage("a", `INSERT INTO t VALUES ('one', 'stray')`)
	p.exec("b", `INSERT INTO t VALUES ('one', 'x')`)
	p.deliver()
	p.round()
	if why := p.settled(); why != "" {
		t.Error(why)
	}
	if got := p.rows("a"); got != "one=x " {
		t.Errorf("got the rows %q, want the one of the peer", got)
	}
	for _, name := range p.names {
		got := ""
		p.must(each(p.n[name].program, func(r *sqlite3.Stmt) error { got += r.ColumnText(0); return nil }, `SELECT contents FROM liken_lost`))
		if got != `{"a":"stray"}` {
			t.Errorf("the lost records of %s have %s", name, got)
		}
	}
}
