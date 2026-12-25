package store

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// countsFit says whether the edits of the rows add up to the counter.
func countsFit(t *testing.T, s *Store) {
	t.Helper()
	if err := s.View(func(x replica.Tx) error { return x.(*tx).checkCounter() }); err != nil {
		t.Error(err)
	}
}

// sealEverything does what the agent does a second after an edit.
func sealEverything(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) error {
		state, err := tx.State()
		if err != nil {
			return err
		}
		var rows []replica.Change
		if err := tx.Changes(state.SealedThrough, func(c replica.Change) bool { rows = append(rows, c); return true }); err != nil {
			return err
		}
		for _, row := range rows {
			if err := tx.Seal(row.Key, row.Seq, row.Row.Sum()); err != nil {
				return err
			}
		}
		state.SealedThrough = state.Seq
		return tx.SetState(state)
	}); err != nil {
		t.Fatal(err)
	}
}

// Whatever a program does with its triggers on, no healthy copy may look like one
// with a hidden row. Each case runs on rows with and without a checksum.
func TestTheEditsAddUp(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT);
		CREATE TABLE w (k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`
	for _, c := range []struct {
		name, sql string
		fails     bool
	}{
		{"several rows in one statement", `UPDATE t SET a = 'z'; UPDATE w SET a = 'z'`, false},
		{"a row that changes three times", `BEGIN; UPDATE t SET a = '1' WHERE k = 'a'; UPDATE t SET a = '2' WHERE k = 'a'; UPDATE t SET a = '3' WHERE k = 'a'; COMMIT`, false},
		{"a rollback", `BEGIN; UPDATE t SET a = 'z'; INSERT INTO t VALUES ('n', ''); ROLLBACK`, false},
		{"a savepoint that rolls back", `BEGIN; UPDATE t SET a = 'z'; SAVEPOINT s; DELETE FROM t; ROLLBACK TO s; INSERT INTO t VALUES ('n', ''); COMMIT`, false},
		{"a statement that fails half way", `UPDATE t SET k = 'c' WHERE k < 'c'`, true},
		{"a trigger of the program that ignores a row", `CREATE TEMP TRIGGER no BEFORE UPDATE ON t WHEN old.k = 'b' BEGIN SELECT RAISE(IGNORE); END; UPDATE t SET a = 'z'`, false},
		{"a trigger of the program that aborts", `CREATE TEMP TRIGGER no AFTER UPDATE ON t WHEN old.k = 'b' BEGIN SELECT RAISE(ABORT, 'no'); END; UPDATE t SET a = 'z'`, true},
		{"a trigger of the program that edits another table", `CREATE TEMP TRIGGER also AFTER UPDATE ON t BEGIN INSERT INTO w VALUES ((SELECT max(k) + 1 FROM w), old.k); END; UPDATE t SET a = 'z'`, false},
		{"REPLACE", `REPLACE INTO t VALUES ('a', 'z'), ('n', 'z'); REPLACE INTO w VALUES (1, 'z')`, false},
		{"REPLACE with recursive triggers", `PRAGMA recursive_triggers = ON; REPLACE INTO t VALUES ('a', 'z'), ('n', 'z')`, false},
		{"INSERT OR IGNORE", `INSERT OR IGNORE INTO t VALUES ('a', 'z'), ('n', 'z')`, false},
		{"INSERT OR FAIL", `INSERT OR FAIL INTO t VALUES ('n', 'z'), ('a', 'z')`, true},
		{"an upsert", `INSERT INTO t VALUES ('a', 'z'), ('n', 'z') ON CONFLICT (k) DO UPDATE SET a = excluded.a`, false},
		{"a delete and an insert of one key", `BEGIN; DELETE FROM t WHERE k = 'a'; INSERT INTO t VALUES ('a', 'z'); COMMIT`, false},
		{"another key", `UPDATE t SET k = k || 'x'; UPDATE w SET k = k + 10`, false},
		{"every row deleted", `DELETE FROM t; DELETE FROM w`, false},
	} {
		for _, sealed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, sealed %t", c.name, sealed), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				s := openStore(t, dir, schema)
				p := program(t, dir)
				must(t, p, `INSERT INTO t VALUES ('a', 'x'), ('b', 'x'), ('c', 'x'); INSERT INTO w VALUES (1, 'x'), (2, 'x')`)
				if sealed {
					sealEverything(t, s)
				}
				if err := p.Exec(c.sql); (err != nil) != c.fails {
					t.Fatalf("got the error %v", err)
				}
				countsFit(t, s)
				must(t, p, `DROP TRIGGER IF EXISTS temp.no; INSERT INTO t VALUES ('later', 'x')`)
				sealEverything(t, s)
				must(t, p, `UPDATE t SET a = 'last'`)
				countsFit(t, s)
				must(t, p, `INSERT INTO t VALUES ('more', 'x')`) // in a program that prepared its statements long ago
				sealEverything(t, s)
				countsFit(t, s)
			})
		}
	}
}

// The agent changes the same numbers: a merge writes rows, a seal moves
// sealed_through forwards in batches, and the scrub can move it back.
func TestTheEditsAddUpAfterTheAgentWrites(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	put := func(k string, at int64) {
		t.Helper()
		row := replica.Row{Key: textKey(k), Version: replica.Version{Stamp: replica.Stamp{At: at, Site: 9, N: at}, From: at}}
		if err := s.Update(func(tx replica.Tx) error { return tx.Put(row) }); err != nil {
			t.Fatal(err)
		}
		countsFit(t, s)
	}
	must(t, p, `INSERT INTO t VALUES ('a', 'x'), ('b', 'x'), ('c', 'x')`)
	put("a", math.MaxInt32) // over an edit with no checksum
	put("new", 1)
	for _, through := range []int64{1, 3, 5, 2, 0, 4} {
		if err := s.Update(func(tx replica.Tx) error {
			state, err := tx.State()
			if err != nil {
				return err
			}
			state.SealedThrough = through
			return tx.SetState(state)
		}); err != nil {
			t.Fatal(err)
		}
		countsFit(t, s)
		must(t, p, `UPDATE t SET a = a || 'y' WHERE k IN ('b', 'new')`)
		countsFit(t, s)
	}
	sealEverything(t, s)
	put("b", math.MaxInt32) // over a sealed row
}

// Programs write while the agent seals. A long transaction of one ends only after
// a seal had to wait for it.
func TestTheEditsAddUpWhileTheAgentSeals(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := openStore(t, dir, small)
	done := make(chan error)
	for i := range 2 {
		p := program(t, dir)
		go func() {
			done <- p.Exec(fmt.Sprintf(`PRAGMA busy_timeout = 20000; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 2000) INSERT INTO t SELECT '%d ' || i, '' FROM n`, i))
			for j := range 200 {
				if err := do(p, `UPDATE t SET a = a || 'x' WHERE k = ?`, fmt.Sprintf("%d %d", i, j%7+1)); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for left := 4; left > 0; {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			left--
		default:
			sealEverything(t, s)
			countsFit(t, s)
		}
	}
	countsFit(t, s)
}

// hide takes a row out of the index of the counter, as damage can.
func hide(k string) string {
	return `PRAGMA writable_schema = ON;
		DROP INDEX liken_seq_t; CREATE INDEX liken_seq_t ON liken_sync_t(liken_seq, liken_edits) WHERE k <> '` + k + `';
		UPDATE sqlite_schema SET sql = 'CREATE INDEX "liken_seq_t" ON "liken_sync_t"(liken_seq, liken_edits)' WHERE name = 'liken_seq_t';
		PRAGMA writable_schema = RESET`
}

// The index loses the newest edit, or one between two others. The read of the
// changes then says so, and does not end as if there were no edit. The next start
// builds the index again, and the edit is there. No number was used twice, so the
// copy keeps its site.
func TestAHiddenEditIsFound(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, hidden := range []string{"one", "two", "three"} {
		t.Run(hidden, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('one', 'x'), ('two', 'x'), ('three', 'x')`)
			// An index of the other rows gets the definition of an index of all rows.
			must(t, p, hide(hidden))
			read := func(s *Store) (keys []string, err error) {
				return keys, s.View(func(tx replica.Tx) error {
					return tx.Changes(0, func(c replica.Change) bool { keys = append(keys, string(c.Key.Values[0].Bytes)); return true })
				})
			}
			if keys, err := read(s); !errors.Is(err, errContradiction) || errors.Is(err, ErrDamaged) || len(keys) != 2 {
				t.Errorf("the read gave %v and the error %v, want 2 rows and %v", keys, err, errContradiction)
			}
			again, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if keys, err := read(again); err != nil || len(keys) != 3 || again.HasNewSite() {
				t.Errorf("after the repair the read gave %v and the error %v", keys, err)
			}
			if err := each(p, func(r *sqlite3.Stmt) error {
				if text := r.ColumnText(0); text != "ok" {
					t.Error(text)
				}
				return nil
			}, `PRAGMA integrity_check`); err != nil {
				t.Error(err)
			}
		})
	}
}

// No answer may call a hidden edit durable, and it reaches the peers after the
// next start.
func TestAHiddenEditIsNotDurable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b", "c")
	a := p.n["a"]
	must(t, a.program, `INSERT INTO t VALUES ('hidden', 'x'), ('seen', 'x')`)
	must(t, a.program, hide("hidden"))
	state, err := a.store.state()
	if err != nil {
		t.Fatal(err)
	}
	p.take("a")(a.copy.Wait(p.now, 1, state.Site, 0, state.Seq))
	p.deliver()
	if len(a.answers) > 0 && a.answers[0].Err == nil {
		t.Error("the agent called the edit durable")
	}
	if err := p.failed["a"]; !errors.Is(err, errContradiction) {
		t.Errorf("the agent goes on with the error %v, want %v", err, errContradiction)
	}
	if err := p.restart("a", "boot"); err != nil {
		t.Fatal(err)
	}
	p.round()
	if problem := p.settled(); problem != "" || p.rows("b") != "hidden=x seen=x " {
		t.Errorf("b has the rows %s: %s", p.rows("b"), problem)
	}
}
