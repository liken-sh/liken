package main

// What these tests read: what one run of the color fact leaves in a film's
// ledger, which films are in its gap, and what the walk makes of the ledger
// when the tiles changed since.

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	colorFilm   = "Quiet Harbor (1931)"
	colorFilmID = "movie:tmdb:1931"
)

// A film in a movie library: its folder on the volume, and what a walk of it
// puts in the catalog.
type colorWorld struct {
	catalog *Catalog
	work    *enricher
	root    string
	log     func() string
}

// The one subgenre that reads the pictures.
var blackAndWhites = []CatalogSubgenre{{Theme: "black-and-white", Name: "In Black and White", Picture: pictureBlackAndWhite}}

func newColorWorld(t *testing.T) colorWorld {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	root := t.TempDir()
	work, log := testEnricher(t, libraryKindMovies, root, catalog)
	work.subgenres.list = blackAndWhites
	writeFile(t, filepath.Join(root, colorFilm, colorFilm+".mkv"), "video")
	writeFile(t, filepath.Join(root, colorFilm, movieNFOName),
		`<movie><title>Quiet Harbor</title><year>1931</year><uniqueid type="tmdb">1931</uniqueid>`+
			`<fileinfo><streamdetails><video><durationinseconds>5400</durationinseconds></video></streamdetails></fileinfo></movie>`)
	return colorWorld{catalog: catalog, work: work, root: root, log: log.String}
}

// Draws the tiles of one video of the film, 40 pictures of one scene.
func (w colorWorld) tiles(t *testing.T, video string, film filmScene) string {
	t.Helper()
	directory := filepath.Join(w.root, colorFilm, video+trickplayExtension)
	drawTiles(t, directory, 40, film)
	return directory
}

// A walk of the film's folder, written to the catalog.
func (w colorWorld) walk(t *testing.T) *walkResult {
	t.Helper()
	result := readFolder(w.work.folderScan(), filepath.Join(w.root, colorFilm))
	if err := upsertWalk(t.Context(), w.catalog, result); err != nil {
		t.Fatal(err)
	}
	return result
}

func (w colorWorld) run(t *testing.T) {
	t.Helper()
	if err := w.work.colorFact(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (w colorWorld) gap(t *testing.T) []string {
	t.Helper()
	ids, err := w.work.gaps(t.Context(), factColor, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func (w colorWorld) ledger(t *testing.T) likenLedger {
	t.Helper()
	return artLedger(t, filepath.Join(w.root, colorFilm), factColor)
}

func TestTheColorFactMeasuresEachVideoOfAFilm(t *testing.T) {
	world := newColorWorld(t)
	writeFile(t, filepath.Join(world.root, colorFilm, colorFilm+" - Colorized.mkv"), "video")
	world.tiles(t, colorFilm, grayScene)
	world.tiles(t, colorFilm+" - Colorized", colorScene)
	world.walk(t)

	world.run(t)

	var measured []string
	for _, entry := range world.ledger(t).Colors {
		measured = append(measured, entry.Path)
		if entry.Pictures != 40 || entry.Tiles == 0 || entry.Measurement != colorMeasurement {
			t.Errorf("entry = %+v, want 40 pictures, the time of the tiles, and the version", entry)
		}
	}
	if want := []string{colorFilm + " - Colorized.mkv", colorFilm + ".mkv"}; !slices.Equal(measured, want) {
		t.Errorf("the ledger holds %v, want %v", measured, want)
	}
	themes, err := world.catalog.queryStrings(t.Context(), `SELECT theme || ' ' || evidence FROM themes`, nil)
	if want := []string{`black-and-white [["picture",4,"100% of the pictures have no color"]]`}; err != nil || !slices.Equal(themes, want) {
		t.Errorf("themes = %v, %v, want %v", themes, err, want)
	}
	if rows := world.walk(t).themes; len(rows) != 1 || rows[0].Theme != "black-and-white" {
		t.Errorf("the next walk scores %+v, want the same theme", rows)
	}
	if !strings.Contains(world.log(), "measured the color of 1 films") {
		t.Errorf("log = %q, want the count of the run", world.log())
	}
}

// The catalog still holds a film for a while after its folder is gone.
func TestAFilmThatLeftTheVolumeIsTriedOnceAndNotMadeAgain(t *testing.T) {
	world := newColorWorld(t)
	world.tiles(t, colorFilm, grayScene)
	world.walk(t)
	if err := os.RemoveAll(filepath.Join(world.root, colorFilm)); err != nil {
		t.Fatal(err)
	}

	world.run(t)

	if _, err := os.Stat(filepath.Join(world.root, colorFilm)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the fact made the film's folder again, or the stat failed: %v", err)
	}
	if gap := world.gap(t); len(gap) != 0 {
		t.Errorf("gap = %v, want the film out of it until another day", gap)
	}
}

func TestAFilmIsInTheColorGapOnceItHasTiles(t *testing.T) {
	world := newColorWorld(t)
	world.walk(t)
	if got := world.gap(t); len(got) != 0 {
		t.Errorf("the gap of a film with no tiles = %v, want none", got)
	}

	world.tiles(t, colorFilm, grayScene)
	world.walk(t)
	if got := world.gap(t); !slices.Equal(got, []string{colorFilmID}) {
		t.Errorf("the gap = %v, want the film", got)
	}

	world.run(t)
	if got := world.gap(t); len(got) != 0 {
		t.Errorf("the gap after the run = %v, want none", got)
	}
}

// The walk keeps the attempt of a film only while the ledger describes the
// tiles that are there now.
func TestAWalkOpensTheColorGapWhenTheTilesChanged(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, world colorWorld, tiles string)
		want   int
	}{
		{"nothing changed", func(*testing.T, colorWorld, string) {}, 0},
		{"the tiles were made again", func(t *testing.T, _ colorWorld, tiles string) {
			if err := os.Chtimes(tiles, ledgerTime, ledgerTime); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"an earlier version measured them", func(t *testing.T, world colorWorld, _ string) {
			err := world.work.writer.updateLikenLedger(filepath.Join(world.root, colorFilm), factColor,
				func(ledger *likenLedger) { ledger.Colors[0].Measurement = colorMeasurement - 1 })
			if err != nil {
				t.Fatal(err)
			}
		}, 1},
		// Another cluster can run a newer operator over the same volume.
		{"a later version measured them", func(t *testing.T, world colorWorld, _ string) {
			err := world.work.writer.updateLikenLedger(filepath.Join(world.root, colorFilm), factColor,
				func(ledger *likenLedger) { ledger.Colors[0].Measurement = colorMeasurement + 1 })
			if err != nil {
				t.Fatal(err)
			}
		}, 0},
		{"another video got tiles", func(t *testing.T, world colorWorld, _ string) {
			writeFile(t, filepath.Join(world.root, colorFilm, colorFilm+" - Restored.mkv"), "video")
			world.tiles(t, colorFilm+" - Restored", grayScene)
		}, 1},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			world := newColorWorld(t)
			tiles := world.tiles(t, colorFilm, grayScene)
			world.walk(t)
			world.run(t)
			test.change(t, world, tiles)

			result := world.walk(t)

			if got := result.reopened.missing[factColor]; got != test.want {
				t.Errorf("the walk reopened %d films, want %d", got, test.want)
			}
		})
	}
}

// A film whose tiles are gone leaves the theme.
func TestAFilmWhoseTilesAreGoneLeavesTheTheme(t *testing.T) {
	world := newColorWorld(t)
	tiles := world.tiles(t, colorFilm, grayScene)
	world.walk(t)
	world.run(t)
	if err := os.RemoveAll(tiles); err != nil {
		t.Fatal(err)
	}

	if got := world.walk(t).themes; got != nil {
		t.Errorf("the walk scores %+v, want nothing", got)
	}
}

// A sheet that will not open is an attempt with its reason, and the film is
// out of the gap until the error window has passed.
func TestABrokenSheetIsAnErrorAttempt(t *testing.T) {
	world := newColorWorld(t)
	tiles := world.tiles(t, colorFilm, grayScene)
	writeFile(t, filepath.Join(tiles, drawnLayout, "0.jpg"), "not a picture")
	world.walk(t)

	world.run(t)

	attempts := world.ledger(t).Attempts
	if len(attempts) != 1 || attempts[0].Result != attemptError || !strings.Contains(attempts[0].Reason, "sheet 0.jpg") {
		t.Errorf("attempts = %+v, want one error that names the sheet", attempts)
	}
	world.walk(t)
	if got := world.gap(t); len(got) != 0 {
		t.Errorf("the gap = %v, want none inside the error window", got)
	}
}

// A narrowed Job measures only the folders it names.
func TestTheColorFactStaysInItsScope(t *testing.T) {
	world := newColorWorld(t)
	world.tiles(t, colorFilm, grayScene)
	world.walk(t)
	world.work.scopes = []string{"Some Other Film (1999)"}

	world.run(t)

	if got := world.ledger(t).Colors; len(got) != 0 {
		t.Errorf("the ledger holds %+v, want nothing for a film out of scope", got)
	}
}

// A folder that refuses the ledger would leave the film at the front of the
// gap on every pass. The refusal is found before any sheet is read, because
// the volume holds no attempt and each walk opens the gap again. The sheet
// here is broken, so a run that read it would log it.
func TestAFilmWhoseLedgerIsRefusedIsNotMeasured(t *testing.T) {
	cases := map[string]func(t *testing.T, folder string){
		"the directory cannot be made": func(t *testing.T, folder string) {
			writeFile(t, filepath.Join(folder, likenDirectory), "a file where the directory goes")
		},
		"the directory takes no file": func(t *testing.T, folder string) {
			liken := filepath.Join(folder, likenDirectory)
			if err := os.Mkdir(liken, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(liken, 0o755) })
		},
		"the ledger is not one": func(t *testing.T, folder string) {
			writeFile(t, filepath.Join(folder, likenDirectory, likenLedgerName(factColor)), "colors: [")
		},
	}
	for name, refuse := range cases {
		t.Run(name, func(t *testing.T) {
			world := newColorWorld(t)
			tiles := world.tiles(t, colorFilm, grayScene)
			writeFile(t, filepath.Join(tiles, drawnLayout, "0.jpg"), "not a picture")
			world.walk(t)
			refuse(t, filepath.Join(world.root, colorFilm))

			world.run(t)

			if got := world.gap(t); len(got) != 0 {
				t.Errorf("the gap = %v, want none until the error window has passed", got)
			}
			if log := world.log(); strings.Contains(log, "measure") || !strings.Contains(log, "could not write the color ledger") {
				t.Errorf("log = %q, want the refusal, no sheet read, and no count", log)
			}
		})
	}
}

// The fact runs beside the walk of its Job. The walk's sweep keeps the refused
// attempt, so the next pass of the same Job doesn't try the film again.
func TestARefusedColorAttemptOutlivesTheSweepBesideIt(t *testing.T) {
	world := newColorWorld(t)
	world.tiles(t, colorFilm, grayScene)
	epoch, err := world.catalog.beginMarks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(world.root, colorFilm)
	if err := flushWalk(t.Context(), world.catalog, readFolder(world.work.folderScan(), folder), epoch); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, likenDirectory), "a file where the directory goes")
	world.run(t)

	if _, err := pruneLibrary(t.Context(), world.catalog, world.work.library, epoch); err != nil {
		t.Fatal(err)
	}

	if got := world.gap(t); len(got) != 0 {
		t.Errorf("the gap = %v, want none until the error window has passed", got)
	}
}

// A library of movies runs the phase unless its owner turns it off.
func TestTheColorPhaseRunsForMoviesThatDoNotTurnItOff(t *testing.T) {
	off, on := false, true
	cases := []struct {
		name  string
		kind  string
		color LibraryColor
		want  bool
	}{
		{"a library of movies that states nothing", libraryKindMovies, LibraryColor{}, true},
		{"a library of movies that turns it on", libraryKindMovies, LibraryColor{Enabled: &on}, true},
		{"a library of movies that turns it off", libraryKindMovies, LibraryColor{Enabled: &off}, false},
		{"a library of series", libraryKindSeries, LibraryColor{}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := &Library{Spec: LibrarySpec{Kind: test.kind, Color: test.color}}
			plan := libraryJob{mode: jobModeWalk, phases: servedPhases(library, providerSet{})}

			job := buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			if got := jobContainer(job, colorContainerName) != nil; got != test.want {
				t.Errorf("the Job has the container = %v, want %v", got, test.want)
			}
		})
	}
}

func TestTheStatusCountsTheColorOnlyWhereItRuns(t *testing.T) {
	off := false
	cases := []struct {
		name  string
		color LibraryColor
		want  map[string]int
	}{
		{"a library that states nothing", LibraryColor{}, map[string]int{factColor: 7, factProbe: 2}},
		{"a library that turns it off", LibraryColor{Enabled: &off}, map[string]int{factProbe: 2}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Color = test.color
			seen := scanning()
			seen.report = &libraryReport{Gaps: map[string]int{factColor: 7, factProbe: 2}}

			if got := deriveLibraryStatus(library, seen, testNow).Gaps; !maps.Equal(got, test.want) {
				t.Errorf("status.gaps = %v, want %v", got, test.want)
			}
			if len(seen.report.Gaps) != 2 {
				t.Error("the status changed the report that the schedule reads")
			}
		})
	}
}

// A cluster that turns the fact off runs the walk and no color container, and
// the ledger on the volume is another cluster's.
func TestAWalkReadsTheColorThatAnotherClusterMeasured(t *testing.T) {
	writer := newColorWorld(t)
	writer.tiles(t, colorFilm, grayScene)
	writer.walk(t)
	writer.run(t)

	catalog, _ := newSQLiteCatalog(t)
	reading, _ := testEnricher(t, libraryKindMovies, writer.root, catalog)
	reading.subgenres.list = blackAndWhites
	reader := colorWorld{catalog: catalog, work: reading, root: writer.root}
	reader.walk(t)

	themes, err := catalog.queryStrings(t.Context(), `SELECT theme FROM themes`, nil)
	if want := []string{blackAndWhites[0].Theme}; err != nil || !slices.Equal(themes, want) {
		t.Errorf("themes = %v, %v, want %v", themes, err, want)
	}
}
