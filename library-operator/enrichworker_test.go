package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// testEnricher builds one enricher over a temporary volume and a real
// catalog, the way the container is built from its environment.
func testEnricher(t *testing.T, kind, root string, catalog *Catalog) (*enricher, *bytes.Buffer) {
	t.Helper()
	log := &bytes.Buffer{}
	return &enricher{
		library: "house/movies",
		kind:    kind,
		root:    root,
		job:     "movies-enrich",
		worker:  workerEnrich,
		catalog: catalog,
		writer:  newVolumeWriter("movies-enrich"),
		log:     log,

		dialogueTime: dialogueVideoTimeout,
	}, log
}

func TestAnEnricherReadsItsWholeWiringOutOfTheEnvironment(t *testing.T) {
	t.Setenv(libraryNamespaceVariable, "house")
	t.Setenv(libraryNameVariable, "movies")
	t.Setenv(libraryKindVariable, libraryKindMovies)
	t.Setenv(libraryRootVariable, "media")
	t.Setenv(catalogDatabaseVariable, testDatabase(t, catalogSchemaPath))
	t.Setenv(jobNameVariable, "movies-enrich")
	t.Setenv(scanPathVariable, "")
	t.Setenv(syncTimeoutVariable, "90s")
	t.Setenv(libraryWorkerVariable, workerEnrich)

	work, err := newEnricher(&bytes.Buffer{})

	if err != nil {
		t.Fatal(err)
	}
	if work.library != "house/movies" || work.kind != libraryKindMovies {
		t.Errorf("enricher = %+v, want the Library the environment names", work)
	}
	if work.root != filepath.Join(libraryMountPath, "media") {
		t.Errorf("root = %q, want the root under the mount", work.root)
	}
	if len(work.scopes) != 0 {
		t.Errorf("scopes = %q, want the whole library", work.scopes)
	}
	if work.syncTimeout != 90*time.Second {
		t.Errorf("syncTimeout = %s, want the wait the environment names", work.syncTimeout)
	}
}

func TestAnEnricherWithNoEnvironmentTakesTheDefaults(t *testing.T) {
	for _, name := range []string{libraryNamespaceVariable, libraryNameVariable, libraryKindVariable,
		libraryRootVariable, jobNameVariable, scanPathVariable,
		syncTimeoutVariable} {
		t.Setenv(name, "")
	}
	t.Setenv(libraryWorkerVariable, workerEnrich)
	t.Setenv(catalogDatabaseVariable, testDatabase(t, catalogSchemaPath))

	work, err := newEnricher(&bytes.Buffer{})

	if err != nil {
		t.Fatal(err)
	}
	if work.root != libraryMountPath {
		t.Errorf("root = %q, want the mount itself", work.root)
	}
	if work.writer.job != "job" {
		t.Errorf("the writer names %q, want the fallback", work.writer.job)
	}
	if work.syncTimeout != defaultSyncTimeout {
		t.Errorf("syncTimeout = %s, want the default", work.syncTimeout)
	}
}

func TestANarrowedJobWorksOverItsOwnFoldersAlone(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Action", "The Long Survey (1982)", "survey.mkv"), "video")
	writeFile(t, filepath.Join(root, "Action", "The Long Survey (1982)", "extras", "making-of.mkv"), "video")
	writeFile(t, filepath.Join(root, "Action", "Orbit (1979)", "orbit.mkv"), "video")
	writeFile(t, filepath.Join(root, "Signal Hill", "Season 01", "Signal Hill - S01E01.mkv"), "video")
	survey := filepath.Join("Action", "The Long Survey (1982)")
	orbit := filepath.Join("Action", "Orbit (1979)")

	cases := []struct {
		name       string
		kind       string
		scanPaths  []string
		wantScopes []string
		inScope    string
		outScope   string
	}{
		{
			name:       "a relative folder under the root",
			kind:       libraryKindMovies,
			scanPaths:  []string{"Action/The Long Survey (1982)"},
			wantScopes: []string{survey},
			inScope:    filepath.Join(survey, "survey.mkv"),
			outScope:   filepath.Join(orbit, "orbit.mkv"),
		},
		{
			name:       "the media server's own absolute path",
			kind:       libraryKindMovies,
			scanPaths:  []string{"/data/media/Action/The Long Survey (1982)"},
			wantScopes: []string{survey},
			inScope:    filepath.Join(survey, "survey.mkv"),
			outScope:   "Other/other.mkv",
		},
		{
			name:       "two folders",
			kind:       libraryKindMovies,
			scanPaths:  []string{"Action/The Long Survey (1982)", "Action/Orbit (1979)"},
			wantScopes: []string{survey, orbit},
			inScope:    filepath.Join(orbit, "orbit.mkv"),
			outScope:   "Other/other.mkv",
		},
		{
			name:      "a folder the volume does not hold",
			kind:      libraryKindMovies,
			scanPaths: []string{"Action/The Long Survey (1982)", "Action/Not There"},
			inScope:   "anything at all",
		},
		{
			name:      "the root itself",
			kind:      libraryKindMovies,
			scanPaths: []string{"/"},
			inScope:   "anything at all",
		},
		{
			name:    "no folder at all",
			kind:    libraryKindMovies,
			inScope: "anything at all",
		},
		{
			name:       "a film's video",
			kind:       libraryKindMovies,
			scanPaths:  []string{"/data/media/Action/The Long Survey (1982)/survey.mkv"},
			wantScopes: []string{survey},
			inScope:    filepath.Join(survey, "poster.jpg"),
			outScope:   filepath.Join(orbit, "poster.jpg"),
		},
		{
			name:       "a video in a film's extras folder",
			kind:       libraryKindMovies,
			scanPaths:  []string{"/data/media/Action/The Long Survey (1982)/extras/making-of.mkv"},
			wantScopes: []string{survey},
			inScope:    filepath.Join(survey, "poster.jpg"),
			outScope:   filepath.Join(orbit, "poster.jpg"),
		},
		{
			name:       "an episode's video",
			kind:       libraryKindSeries,
			scanPaths:  []string{"/tv/Signal Hill/Season 01/Signal Hill - S01E01.mkv"},
			wantScopes: []string{"Signal Hill"},
			inScope:    filepath.Join("Signal Hill", "season01-poster.jpg"),
			outScope:   filepath.Join("Action", "poster.jpg"),
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			work, _ := testEnricher(t, test.kind, root, nil)
			work.scanPaths = test.scanPaths
			work.scopes = work.narrowedScopes()

			if !slices.Equal(work.scopes, test.wantScopes) {
				t.Fatalf("scopes = %q, want %q", work.scopes, test.wantScopes)
			}
			if !work.inScope(test.inScope) {
				t.Errorf("%q reads as out of scope", test.inScope)
			}
			if test.outScope != "" && work.inScope(test.outScope) {
				t.Errorf("%q reads as in scope", test.outScope)
			}
		})
	}
}

func TestTheLedgerFolderOfAFileIsTheOneTheWalkReads(t *testing.T) {
	cases := []struct {
		name       string
		kind       string
		absolute   string
		wantFolder string
		wantEntry  string
	}{
		{
			name:       "a movie's own video",
			kind:       libraryKindMovies,
			absolute:   "/library/The Long Survey (1982)/survey.mkv",
			wantFolder: "/library/The Long Survey (1982)",
			wantEntry:  "survey.mkv",
		},
		{
			name:       "a trailer beside the feature",
			kind:       libraryKindMovies,
			absolute:   "/library/The Long Survey (1982)/trailers/teaser.mkv",
			wantFolder: "/library/The Long Survey (1982)",
			wantEntry:  "trailers/teaser.mkv",
		},
		{
			name:       "an episode in a season folder",
			kind:       libraryKindSeries,
			absolute:   "/library/Pine Hollow/Season 01/s01e01.mkv",
			wantFolder: "/library/Pine Hollow/Season 01",
			wantEntry:  "s01e01.mkv",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			folder, entry := likenFolderFor(test.kind, test.absolute)
			if folder != test.wantFolder || entry != test.wantEntry {
				t.Errorf("likenFolderFor = %q, %q, want %q, %q", folder, entry, test.wantFolder, test.wantEntry)
			}
		})
	}
}

func TestAnEnricherThatCannotReachItsSidecarFails(t *testing.T) {
	work, _ := testEnricher(t, libraryKindMovies, t.TempDir(),
		refusingEverything())

	if _, err := work.gaps(t.Context(), factProbe, ledgerTime); err == nil {
		t.Error("the gap read reported no error, want one")
	}
}

// A container counts under the worker its environment names.
func TestAnEnricherReadsItsWorkerOutOfTheEnvironment(t *testing.T) {
	cases := []struct {
		name  string
		named string
		want  string
	}{
		{name: "a phase of a library Job", named: workerEnrich, want: workerEnrich},
		{name: "a container of another worker", named: workerScan, want: workerScan},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			t.Setenv(catalogDatabaseVariable, testDatabase(t, catalogSchemaPath))
			t.Setenv(libraryWorkerVariable, one.named)
			t.Setenv(libraryContainerVariable, factProbe)

			work, err := newEnricher(&bytes.Buffer{})

			if err != nil {
				t.Fatal(err)
			}
			if work.worker != one.want {
				t.Errorf("worker = %q, want %q", work.worker, one.want)
			}
			if work.tallies.worker != one.want {
				t.Errorf("the recorder's worker = %q, want %q", work.tallies.worker, one.want)
			}
			if work.tallies.container != factProbe {
				t.Errorf("the recorder's container = %q, want %q",
					work.tallies.container, factProbe)
			}
		})
	}
}

// A container whose environment names no worker is a manifest to repair, and
// never a run under the enricher's name.
func TestAnEnricherWithNoWorkerFails(t *testing.T) {
	t.Setenv(libraryWorkerVariable, "")

	_, err := newEnricher(&bytes.Buffer{})

	if err == nil || !strings.Contains(err.Error(), libraryWorkerVariable) {
		t.Errorf("newEnricher = %v, want an error naming %s", err, libraryWorkerVariable)
	}
}
