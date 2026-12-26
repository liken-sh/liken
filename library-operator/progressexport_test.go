package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/synctest"
)

// exported runs the export of a move and returns its statements.
func exported(t *testing.T, move *moving) []string {
	t.Helper()
	body := &strings.Builder{}
	if err := progressExport(t.Context(), move.source, move.database, move.store, body, io.Discard); err != nil {
		t.Fatal(err)
	}
	var statements []string
	if err := json.Unmarshal([]byte(body.String()), &statements); err != nil {
		t.Fatalf("the export is no body for the write API: %v\n%s", err, body)
	}
	return statements
}

// goesBack answers whether Corrosion has the rows of the Database after the
// statements. The file of the test has no triggers of Corrosion, so its change
// records are gone, and only the rows are compared.
func goesBack(t *testing.T, move *moving, statements []string) bool {
	t.Helper()
	var bare []string
	for _, table := range progressTables {
		bare = append(bare, `DROP TABLE IF EXISTS `+table+`__crsql_clock`, `DROP TABLE IF EXISTS `+table+`__crsql_pks`)
	}
	after, err := readProgressCopy(t.Context(), corrosionCopy(t, "united", append(bare, statements...)...), false)
	if err != nil {
		t.Fatal(err)
	}
	wanted, err := readProgressCopy(t.Context(), move.database, false)
	if err != nil {
		t.Fatal(err)
	}
	return after.sameRows(wanted)
}

func TestAnExportBringsWhatChangedSinceTheMove(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	if err := move.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if statements := exported(t, move); len(statements) != 0 {
		t.Fatalf("with equal stores the export has %d statements", len(statements))
	}
	wrote(t, move.store,
		statement{sql: `INSERT INTO plays (play, player, position) VALUES ('metropolis', 'it''s; <den> ?1', 7)`},
		statement{sql: `INSERT INTO play_people (play, person) VALUES ('metropolis', 'someone')`},
		statement{sql: `UPDATE plays SET position = position + 60 WHERE play = (SELECT MIN(play) FROM plays WHERE play <> 'metropolis')`},
		statement{sql: `DELETE FROM play_people WHERE person = (SELECT MIN(person) FROM play_people WHERE person <> 'someone')`},
		statement{sql: `DELETE FROM recommendations WHERE recommendation = (SELECT MIN(recommendation) FROM recommendations)`})

	statements := exported(t, move)

	if !goesBack(t, move, statements) {
		t.Errorf("Corrosion does not equal the Database after\n%s", strings.Join(statements, "\n"))
	}
	if goesBack(t, move, nil) {
		t.Error("the stores were equal without the export, so the test shows nothing")
	}
}

// Without its import a Database lacks every row, and it has deleted none.
func TestAnExportDeletesNothingThatTheDatabaseLacks(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	if statements := exported(t, move); len(statements) != 0 {
		t.Errorf("the export of an empty Database has\n%s", strings.Join(statements, "\n"))
	}
}

func TestAnExportNeedsACopyThatHasCaughtUp(t *testing.T) {
	move := newMoving(t, corrosionCopy(t, "united"))
	body := &strings.Builder{}
	if err := progressExport(context.Background(), move.source, move.database, behind{move.store}, body, io.Discard); err == nil || body.Len() > 0 {
		t.Errorf("the export answers %v and prints %q", err, body)
	}
}

func TestAnExportTakesItsStoresFromTheContainer(t *testing.T) {
	body := &strings.Builder{}
	if err := exportHere(t.Context(), body, io.Discard); err == nil || !strings.Contains(err.Error(), progressDatabaseAnnotation) {
		t.Errorf("without a Database the export answers %v", err)
	}
	source := corrosionCopy(t, "united")
	synctest.Test(t, func(t *testing.T) {
		t.Setenv(progressDatabaseVariable, newMoving(t, source).database)
		t.Setenv(progressAPIVariable, source)

		if err := exportHere(t.Context(), body, io.Discard); err == nil || !strings.Contains(err.Error(), "not caught up") || body.Len() > 0 {
			t.Errorf("without an agent the export answers %v and prints %q", err, body)
		}
	})
}

func TestAnExportOfAStoreThatIsNotSoundPrintsNothing(t *testing.T) {
	for name, source := range map[string]string{
		"Corrosion does not answer": "http://127.0.0.1:1",
		"Corrosion has a fault":     corrosionCopy(t, "united", `DELETE FROM plays`),
	} {
		t.Run(name, func(t *testing.T) {
			move, body := newMoving(t, source), &strings.Builder{}
			if err := progressExport(t.Context(), move.source, move.database, move.store, body, io.Discard); err == nil || body.Len() > 0 {
				t.Errorf("the export answers %v and prints %q", err, body)
			}
		})
	}
}
