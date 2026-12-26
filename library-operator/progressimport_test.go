package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// moving is an import from a copy of Corrosion into a new Database.
type moving struct {
	progressImport
	held  *storeFile
	agent *notifytest.Server
	said  *strings.Builder
}

func newMoving(t *testing.T, source string) *moving {
	t.Helper()
	dir := databaseVolume(t, progressSchemaPath)
	store, agent := openTestStore(t, dir)
	said := &strings.Builder{}
	return &moving{held: store, agent: agent, said: said,
		progressImport: progressImport{source: source, database: dir, store: store, out: said}}
}

// sameAsSource is the comparison that a person runs after the import.
func (m *moving) sameAsSource(t *testing.T) bool {
	t.Helper()
	return progressCompare(t.Context(), []string{m.source, m.database}, io.Discard, io.Discard) == copiesEqual
}

func (m *moving) empty(t *testing.T) bool {
	t.Helper()
	held, err := readProgressCopy(t.Context(), m.database, false)
	if err != nil {
		t.Fatal(err)
	}
	return !slices.ContainsFunc(progressTables, held.hasRows)
}

func TestAnImportBringsEveryRow(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united",
		`UPDATE plays SET player = 'it''s, char(31) ?1' WHERE play = (SELECT MIN(play) FROM plays)`))

	if err := move.run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if move.empty(t) || !move.sameAsSource(t) {
		t.Errorf("the Database has other rows than Corrosion after\n%s", move.said)
	}
}

func TestAnImportThatRunsAgain(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	if err := move.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, err := move.store.query(t.Context(), statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	if err := move.run(t.Context()); err != nil {
		t.Errorf("the second import answers %v", err)
	}

	after, err := move.store.query(t.Context(), statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
	if err != nil || after != before {
		t.Errorf("the second import wrote: %+v and then %+v, %v", before, after, err)
	}
}

// The recorder starts when the rows are there, also when the import was killed
// before it said so.
func TestAnImportThatRunsAgainAfterANewPlay(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	if err := move.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	wrote(t, move.store, statement{sql: `INSERT INTO plays (play) VALUES ('metropolis')`})
	if err := move.run(t.Context()); err != nil {
		t.Errorf("the import answers %v, although each of its rows is there", err)
	}
	wrote(t, move.store, statement{sql: `UPDATE plays SET position = position + 1`})
	if err := move.run(t.Context()); err == nil {
		t.Error("the import answers that its rows are there, and they are not")
	}
}

func TestAnImportWritesNothingWhen(t *testing.T) {
	refusals := map[string]struct {
		source func(t *testing.T) string
		held   string
		says   string
	}{
		"the Database has another play": {held: `INSERT INTO plays (play) VALUES ('metropolis')`, says: progressDatabaseAnnotation},
		"the Database has a recommendation": {held: `INSERT INTO recommendations (recommendation) VALUES ('r1')`,
			says: "other rows"},
		"Corrosion lost its rows": {says: "no play", source: func(t *testing.T) string {
			return corrosionCopy(t, "united", `DELETE FROM plays`, `DELETE FROM plays__crsql_clock`, `DELETE FROM plays__crsql_pks`)
		}},
		"Corrosion waits for changes": {says: "lacks 3 changes", source: func(t *testing.T) string {
			return corrosionCopy(t, "united", `CREATE TABLE __corro_bookkeeping_gaps (actor_id BLOB, start INTEGER, "end" INTEGER)`,
				`INSERT INTO __corro_bookkeeping_gaps VALUES (x'01', 4, 6)`)
		}},
		"Corrosion has a fault": {says: "faults", source: func(t *testing.T) string {
			return corrosionCopy(t, "united", `DELETE FROM plays`)
		}},
		"the source is a Database": {says: "no store of Corrosion", source: func(t *testing.T) string {
			dir := databaseVolume(t, progressSchemaPath)
			openTestStore(t, dir)
			return dir
		}},
	}
	for name, refused := range refusals {
		t.Run(name, func(t *testing.T) {
			if refused.source == nil {
				refused.source = func(t *testing.T) string { return corrosionCopy(t, "united") }
			}
			move := newMoving(t, refused.source(t))
			if refused.held != "" {
				wrote(t, move.store, statement{sql: refused.held})
			}
			before, err := readProgressCopy(t.Context(), move.database, false)
			if err != nil {
				t.Fatal(err)
			}

			err = move.run(t.Context())

			if err == nil || !strings.Contains(err.Error(), refused.says) {
				t.Errorf("the import answers %v, want %q", err, refused.says)
			}
			if after, err := readProgressCopy(t.Context(), move.database, false); err != nil || !after.sameRows(before) {
				t.Errorf("the refused import changed the Database (%v)", err)
			}
		})
	}
}

// A copy that is new on this machine has no row, and the Database can have them
// all.
func TestAnImportNeedsACopyThatHasCaughtUp(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	move.store = behind{move.held}

	if err := move.run(t.Context()); err == nil || !move.empty(t) {
		t.Errorf("the import answers %v, and the Database is empty: %v", err, move.empty(t))
	}
}

type behind struct{ storeCopy }

func (behind) catchUp(context.Context) (cursor, error) {
	return cursor{}, errors.New("no other machine answers")
}

// The rows of an import are there whole or not at all, and it does not say
// "imported" before another machine has them.
func TestAnImportThatStops(t *testing.T) {
	t.Run("in its transaction", func(t *testing.T) {
		move := newMoving(t, corrosionCopy(t, "united"))
		move.store = cutShort{move.held}
		if err := move.run(t.Context()); err == nil || !move.empty(t) {
			t.Fatalf("the import answers %v, and the Database is empty: %v", err, move.empty(t))
		}

		move.store = move.held
		if err := move.run(t.Context()); err != nil || !move.sameAsSource(t) {
			t.Errorf("the next import answers %v, or has other rows", err)
		}
	})
	t.Run("before its rows are safe", func(t *testing.T) {
		move := newMoving(t, corrosionCopy(t, "united"))
		move.store = &answeringCopy{storeCopy: move.held, answers: []waitAnswer{
			func(func(storeRow) bool) error { return context.DeadlineExceeded }}}
		if err := move.run(t.Context()); err == nil || strings.Contains(move.said.String(), "\nimported") {
			t.Errorf("the import answers %v and says\n%s", err, move.said)
		}
	})
}

// cutShort is a copy whose transaction fails at its last statement.
type cutShort struct{ storeCopy }

func (c cutShort) apply(ctx context.Context, statements []statement) (writeMade, error) {
	return c.storeCopy.apply(ctx, append(slices.Clone(statements), statement{sql: `INSERT INTO nowhere VALUES (1)`}))
}

// The command has no arguments, so the pod's environment names both stores. The
// volume of this test has no agent, which can also be so in a pod.
func TestAnImportTakesItsStoresFromTheContainer(t *testing.T) {
	if err := importHere(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), progressDatabaseAnnotation) {
		t.Errorf("without a Database the import answers %v", err)
	}
	source := corrosionCopy(t, "united")
	synctest.Test(t, func(t *testing.T) {
		move := newMoving(t, source)
		t.Setenv(progressDatabaseVariable, move.database)
		t.Setenv(progressAPIVariable, move.source)

		if err := importHere(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "not caught up") || !move.empty(t) {
			t.Errorf("without an agent the import answers %v", err)
		}
	})
}

func TestAnImportThatCannotReadCorrosionWritesNothing(t *testing.T) {
	move := newMoving(t, "http://127.0.0.1:1")
	if err := move.run(t.Context()); err == nil || !move.empty(t) {
		t.Errorf("without Corrosion the import answers %v", err)
	}
}
