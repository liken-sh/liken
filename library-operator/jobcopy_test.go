package main

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// containerOfJob is the catalog of one container of a Job, after its wait for the
// edits of the other machines. marks is the file that the containers share.
func containerOfJob(t *testing.T, dir, marks string) (*Catalog, error) {
	t.Helper()
	catalog, _ := databaseCatalogWith(t, dir, marks)
	return catalog, awaitSyncedCopy(t.Context(), catalog, syncTarget{}, agentReader{}, time.Minute)
}

// The rows that the Job wrote into the first copy can be gone, so no finished
// run may say that they are safe.
func TestAJobDoesNotEndInAnotherCopy(t *testing.T) {
	cases := []struct {
		name  string
		marks bool
	}{{"one container", false}, {"containers with a file of their own", true}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, marks := databaseVolume(t, catalogSchemaPath), ""
			if c.marks {
				marks = filepath.Join(t.TempDir(), "marks.sqlite")
			}
			synctest.Test(t, func(t *testing.T) {
				catalog, err := containerOfJob(t, dir, marks)
				if err != nil {
					t.Fatal(err)
				}
				wrote(t, catalog.copy, anotherSite)

				err = handOff(t.Context(), catalog, "media/films", closedRun, nil, time.Hour)

				if runs := answered(t, catalog.copy, statement{sql: `SELECT job FROM runs`}); !errors.Is(err, errWriteAgain) || len(runs) != 0 {
					t.Errorf("the hand-off answered %v with the runs %q, want a Job that runs again, and no run", err, runs)
				}
			})
		})
	}
}

// The scan can have written into the copy that is gone, and the container that
// closes the Job starts in the next one.
func TestAContainerFailsInAnotherCopyThanItsJob(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		marks := filepath.Join(t.TempDir(), "marks.sqlite")
		scan, err := containerOfJob(t, dir, marks)
		if err != nil {
			t.Fatal(err)
		}
		_, same := containerOfJob(t, dir, marks)
		wrote(t, scan.copy, anotherSite)

		_, other := containerOfJob(t, dir, marks)
		_, retried := containerOfJob(t, dir, filepath.Join(t.TempDir(), "marks.sqlite"))

		if same != nil || !errors.Is(other, errWriteAgain) || retried != nil {
			t.Errorf("the containers answered %v, %v, and %v, want only the second to fail", same, other, retried)
		}
	})
}
