package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A program can change what the agent keeps for itself. The file is healthy, so
// each row, and each edit that no peer has yet, must survive the repair and reach
// the peers.
func TestAContradictionIsRepairedInPlace(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name    string
		damage  []string
		newSite bool
	}{
		{"the counter is 0", []string{`UPDATE liken_state SET seq = 0`}, true},
		{"the counter is negative", []string{`UPDATE liken_state SET seq = -5`}, true},
		{"the counter went back, and an edit used a number again",
			[]string{`UPDATE liken_state SET seq = seq - 1`, `INSERT INTO t VALUES ('again', 'x')`, `UPDATE liken_state SET seq = seq - 1`}, true},
		{"the state is missing", []string{`DELETE FROM liken_state`}, true},
		{"the recorded schema is no SQL", []string{`UPDATE liken_copy SET schema = 'CREATE TABLF t (k)'`}, false},
		{"the recorded schema is empty", []string{`UPDATE liken_copy SET schema = ''`}, false},
		{"the recorded schema is another one", []string{`UPDATE liken_copy SET schema = 'CREATE TABLE other (k TEXT NOT NULL PRIMARY KEY)'`}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := newPair(t, "a", "b", "c")
			p.exec("a", `INSERT INTO t VALUES ('sent', 'x'), ('changed', 'x'), ('deleted', 'x')`)
			p.round()
			// The agent of a is gone, so nobody has these edits.
			for _, sql := range append([]string{
				`UPDATE liken_state SET whole = 1`, `INSERT INTO t VALUES ('unsent', 'x')`, `UPDATE t SET a = 'y' WHERE k = 'changed'`, `DELETE FROM t WHERE k = 'deleted'`,
			}, c.damage...) {
				must(t, p.n["a"].program, sql)
			}
			want := p.rows("a")
			if err := p.restart("a", "boot"); err != nil {
				t.Fatal(err)
			}
			if got := p.n["a"].store.HasNewSite(); got != c.newSite {
				t.Errorf("a new site: %t, want %t", got, c.newSite)
			}
			// The present site could have used a number twice, so peers can have
			// edits that this copy does not.
			if state, err := p.n["a"].store.state(); err != nil || state.Whole == c.newSite {
				t.Errorf("got the state %+v and the error %v", state, err)
			}
			if got := p.rows("b"); got != want {
				t.Errorf("before any comparison, the peer has the rows %s, want %s", got, want)
			}
			p.round()
			if problem := p.settled(); problem != "" {
				t.Error(problem)
			}
			if got := p.rows("a"); got != want {
				t.Errorf("the copy has the rows %s, want %s", got, want)
			}
			if n := count(t, p.n["a"].program, `SELECT count(*) - count(DISTINCT liken_seq) FROM liken_sync_t`); n != 0 {
				t.Errorf("%d numbers are used twice", n)
			}
		})
	}
}

// Such a repair needs a file that the check calls healthy.
func TestAContradictionInADamagedFileIsNotRepaired(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	w := newWreck(t)
	must(t, program(t, w.dir), `UPDATE liken_state SET seq = 0`)
	for _, page := range w.pages["w"][3:6] {
		breakFile(t, w.dir, (page-1)*testPage, testPage)
	}
	_, err := Open(t.Context(), Options{Dir: w.dir, BootID: testBoot})
	if !errors.Is(err, ErrDamaged) {
		t.Errorf("got the error %v, want %v", err, ErrDamaged)
	}
}

// The agent stops at a contradiction that a program makes while it runs, and does
// not call it damage. The next start repairs it.
func TestAMissingStateWhileTheAgentRuns(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `DELETE FROM liken_state`)
	for name, err := range map[string]error{
		"View":   s.View(func(tx replica.Tx) error { _, err := tx.State(); return err }),
		"Update": s.Update(func(replica.Tx) error { return nil }),
	} {
		if !errors.Is(err, errContradiction) || errors.Is(err, ErrDamaged) {
			t.Errorf("%s: got the error %v, want only %v", name, err, errContradiction)
		}
	}
}

// A write without a version would never reach the other nodes, and nobody would
// see that. So the program gets an error until the agent has repaired the copy.
func TestNoWriteWhileTheStateIsMissing(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x'); DELETE FROM liken_state`)
	writes := []string{`INSERT INTO t VALUES ('two', 'x')`, `UPDATE t SET a = 'y'`, `UPDATE t SET k = 'three' WHERE k = 'one'`, `DELETE FROM t`}
	for _, sql := range writes {
		if err := p.Exec(sql); err == nil || !strings.Contains(err.Error(), "liken_state is missing") {
			t.Errorf("%s: got the error %v", sql, err)
		}
	}
	if n := count(t, p, `SELECT count(*) FROM t WHERE k = 'one' AND a = 'x'`) - count(t, p, `SELECT count(*) FROM t WHERE k <> 'one'`); n != 1 {
		t.Error("a refused write changed a row")
	}
	reopen(t, dir, testBoot)
	for _, sql := range writes {
		must(t, p, sql)
	}
	checkShadow(t, p)
}

// With no accepted schema, only the tables say what the schema was. A program
// could have altered one.
func TestTheSchemaComesFromTheTablesOnlyWhenTheTriggersFit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct{ name, sql, want string }{
		{"nothing else changed", ``, ""},
		{"a column was added", `ALTER TABLE t ADD COLUMN mine`, "is not the one of its table"},
		{"the table is gone", `DROP TABLE t`, "defines no table"},
		{"one of two tables is gone", `DROP TABLE u`, `table "u" is missing`},
	} {
		t.Run(c.name, func(t *testing.T) {
			schema := small + `; CREATE INDEX by_a ON t(a)`
			if strings.Contains(c.sql, "TABLE u") {
				schema += `; CREATE TABLE u(k TEXT NOT NULL PRIMARY KEY)`
			}
			dir := t.TempDir()
			openStore(t, dir, schema)
			p := program(t, dir)
			must(t, p, `UPDATE liken_copy SET schema = 'nothing'; `+c.sql)
			s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
			if c.want != "" {
				if err == nil || errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), c.want) {
					t.Errorf("got the error %v, want one with %q that is not %v", err, c.want, ErrDamaged)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := Compare(t.Context(), readSchema(t, schema), s.Schema()); err != nil || len(s.Schema().Indexes) != 1 {
				t.Errorf("the schema is %q (%v)", s.Schema().Text, err)
			}
		})
	}
}
