package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// openTestCatalog opens the catalog in the volume the way a Job that walks
// does, with a file for its marks.
func openTestCatalog(t *testing.T, dir, marks string) *Catalog {
	t.Helper()
	catalog, end, err := openCatalogFile(t.Context(), dir, marks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(end)
	return catalog
}

func fileScanner(t *testing.T, root, library string, catalog *Catalog) *scanner {
	t.Helper()
	return &scanner{root: root, library: library, kind: libraryKindMovies, catalog: catalog}
}

func walked(t *testing.T, scan *scanner) {
	t.Helper()
	if err := scan.fullWalk(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// changeCount is the counter of the file, which each edit raises.
func changeCount(t *testing.T, catalog *Catalog) int64 {
	t.Helper()
	seen, err := catalog.copy.query(t.Context(), statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return seen.seq
}

var moviePaths = statement{sql: `SELECT library, path FROM movies ORDER BY library, path`}

func TestASecondWalkMakesNoEdit(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	root := titleTree(t, "A (2001)", "B (2002)")
	walked(t, fileScanner(t, root, "media/films", openTestCatalog(t, dir, filepath.Join(t.TempDir(), "first.sqlite"))))
	again := openTestCatalog(t, dir, filepath.Join(t.TempDir(), "second.sqlite"))
	before := changeCount(t, again)

	walked(t, fileScanner(t, root, "media/films", again))

	if got := changeCount(t, again); before == 0 || got != before {
		t.Errorf("the counter went from %d to %d, want no edit", before, got)
	}
}

func TestAWalkOfAFileSweepsWhatLeftTheVolume(t *testing.T) {
	root := titleTree(t, "A (2001)", "B (2002)")
	catalog := openTestCatalog(t, databaseVolume(t, catalogSchemaPath), filepath.Join(t.TempDir(), "marks.sqlite"))
	scan := fileScanner(t, root, "media/films", catalog)
	walked(t, scan)
	if err := os.RemoveAll(filepath.Join(root, "B (2002)")); err != nil {
		t.Fatal(err)
	}

	walked(t, scan)

	if got, want := answered(t, catalog.copy, moviePaths), []string{"media/films A (2001)"}; !slices.Equal(got, want) {
		t.Errorf("the catalog has %q, want %q", got, want)
	}
	if scan.report.RemovedLastSweep != 4 {
		t.Errorf("the sweep removed %d rows, want the movie, its file, its link, and its alias", scan.report.RemovedLastSweep)
	}
}

// Each library has a Job of its own, and all Jobs of a machine write one file.
func TestTwoLibrariesWalkInOneFile(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	var folders []string
	for n := range 40 {
		folders = append(folders, fmt.Sprintf("Invented %02d (2001)", n))
	}
	batchWas := scanFlushBatch
	t.Cleanup(func() { scanFlushBatch = batchWas })
	scanFlushBatch = 4
	var scans []*scanner
	for _, library := range []string{"media/films", "media/shorts"} {
		catalog := openTestCatalog(t, dir, filepath.Join(t.TempDir(), "marks.sqlite"))
		scans = append(scans, fileScanner(t, titleTree(t, folders...), library, catalog))
	}

	var walking sync.WaitGroup
	for _, scan := range scans {
		walking.Go(func() {
			for range 2 {
				if err := scan.fullWalk(t.Context()); err != nil {
					t.Error(err)
				}
			}
		})
	}
	walking.Wait()

	if got := len(answered(t, scans[0].catalog.copy, moviePaths)); got != 80 {
		t.Errorf("the catalog has %d movies, want 40 of each library", got)
	}
}

// The containers of a Job start at the same moment, and share the marks.
func TestSeveralContainersMakeOneFileOfMarks(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	marks := filepath.Join(t.TempDir(), "marks.sqlite")
	catalogs := make([]*Catalog, 8)

	var opening sync.WaitGroup
	for at := range catalogs {
		opening.Go(func() {
			catalog, end, err := openCatalogFile(t.Context(), dir, marks)
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(end)
			catalogs[at] = catalog
			if _, err := catalog.markSeen(t.Context(), []string{fmt.Sprintf("item:%d", at)}, 1); err != nil {
				t.Error(err)
			}
		})
	}
	opening.Wait()

	if t.Failed() {
		return
	}
	if got, err := catalogs[0].countSeen(t.Context(), 1); err != nil || got != len(catalogs) {
		t.Errorf("a container counts %d marks and %v, want %d", got, err, len(catalogs))
	}
}

// SQLite refuses at once to change the mode of a file that another program is
// changing too, and does not wait as it does for a write.
func TestTheFileOfMarksIsMadeByOneContainerAtATime(t *testing.T) {
	for range 20 {
		marks := filepath.Join(t.TempDir(), "marks.sqlite")
		var opening sync.WaitGroup
		start := make(chan struct{})
		for range 8 {
			opening.Go(func() {
				<-start
				opened, err := openWalkMarks(t.Context(), marks)
				if err != nil {
					t.Error(err)
					return
				}
				defer opened.writer.close()
				if err := (&Catalog{marks: opened}).ensureSeen(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		opening.Wait()
	}
}

func TestAFileOfMarksThatCannotBeMadeIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "marks.sqlite")

	if _, _, err := openCatalogFile(t.Context(), databaseVolume(t, catalogSchemaPath), missing); err == nil {
		t.Error("the catalog opened, want an error")
	}
}
