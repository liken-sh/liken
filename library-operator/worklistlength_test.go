package main

// How many videos of a heavy fact's gap one list takes, and which ones: the
// videosPerJob field of each heavy fact's block, read by the close container
// that publishes the list.

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
)

// The field the API server admits is the field the operator reads: an
// integer of at least 1 with no default under each heavy fact's block, read
// by that fact's worker alone.
func TestEachWorkerReadsItsOwnVideosPerJob(t *testing.T) {
	for _, worker := range factWorkers {
		t.Run(worker.fact, func(t *testing.T) {
			field := schemaField(t, librarySchema(t), "schema", "openAPIV3Schema", "properties",
				"spec", "properties", worker.fact, "properties", "videosPerJob").(map[string]any)
			_, defaulted := field["default"]
			if field["type"] != "integer" || field["minimum"] != 1 || defaulted {
				t.Errorf("videosPerJob = %+v, want an integer of at least 1 with no default", field)
			}

			library := studioMovies()
			body := `{"` + worker.fact + `":{"enabled":true,"videosPerJob":50}}`
			if err := json.Unmarshal([]byte(body), &library.Spec); err != nil {
				t.Fatal(err)
			}
			if got := worker.videosPerJob(library); got != 50 {
				t.Errorf("the %s worker reads %d videos per Job, want 50", worker.fact, got)
			}
			total := 0
			for _, other := range factWorkers {
				total += other.videosPerJob(library)
			}
			if total != 50 {
				t.Errorf("the workers read %d videos per Job in all, want the 50 of the %s block alone",
					total, worker.fact)
			}
		})
	}
}

// A movies Library with every heavy fact on, each at the videos per Job
// given, where 0 leaves the field unset.
func cappedMovies(trickplay, appearances, titles int) *Library {
	library := studioMovies()
	library.Spec.Trickplay = LibraryTrickplay{Enabled: true, VideosPerJob: trickplay}
	library.Spec.Appearances = LibraryAppearances{Enabled: true, VideosPerJob: appearances}
	library.Spec.Titles = LibraryTitles{Enabled: true, VideosPerJob: titles}
	return library
}

// The close container holds no credential to read its Library with, so the
// Job names each heavy fact's videosPerJob in its environment, and names
// none where the Library sets none.
func TestTheCloseContainerNamesEachFactsVideosPerJob(t *testing.T) {
	cases := []struct {
		name    string
		library *Library
		lengths string
	}{
		{name: "none set", library: cappedMovies(0, 0, 0)},
		{name: "appearances alone", library: cappedMovies(0, 40, 0), lengths: "appearances=40"},
		{name: "every fact", library: cappedMovies(5, 40, 9), lengths: "trickplay=5,appearances=40,titles=9"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			plan := libraryJob{mode: jobModeGaps, phases: servedPhases(one.library, providerSet{})[:1]}
			job := buildLibraryJob(one.library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			env := containerEnvironment(*jobContainer(job, closeMode))

			if env[libraryWorkListLengthsVariable] != one.lengths {
				t.Errorf("%s = %q, want %q", libraryWorkListLengthsVariable, env[libraryWorkListLengthsVariable],
					one.lengths)
			}
		})
	}
}

// The container reads each fact's length out of its environment. A length
// it cannot read limits nothing, so the list takes the gap as it would with
// no field set.
func TestTheCloseContainerReadsTheVideosPerJob(t *testing.T) {
	t.Setenv(libraryNamespaceVariable, "house")
	t.Setenv(libraryNameVariable, "movies")
	t.Setenv(jobNameVariable, "movies-walk-1")
	t.Setenv(catalogDatabaseVariable, testDatabase(t, catalogSchemaPath))
	t.Setenv(libraryWorkerVariable, workerEnrich)
	t.Setenv(libraryContainerVariable, closeMode)
	t.Setenv(libraryWorkListsVariable, "trickplay,appearances,titles")
	t.Setenv(libraryWorkListLengthsVariable, "trickplay=5,appearances=many,titles=0")

	run, err := newCloseRun(&bytes.Buffer{})

	if err != nil {
		t.Fatal(err)
	}
	if got := run.listLengths; len(got) != 1 || got[factTrickplay] != 5 {
		t.Errorf("lengths = %v, want trickplay at 5 alone", got)
	}
}

// One video of a gap and the time the arrival ledger holds for it, in Unix
// seconds.
type arrivedVideo struct {
	path    string
	arrived int64
}

// A catalog whose trickplay gap holds the videos given.
func arrivedGapCatalog(t *testing.T, videos ...arrivedVideo) *Catalog {
	t.Helper()
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{}
	for _, video := range videos {
		seed.files = append(seed.files, fileRow{Path: video.path, Library: "house/movies", Present: true,
			Type: fileTypeVideo, Role: fileRolePrimary, VideoCodec: "h264", DurationMs: 100000, SizeBytes: 100,
			Arrived: video.arrived})
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}
	return catalog
}

// The paths of the list movies-walk-1 published, by index.
func publishedPaths(t *testing.T, broker *retainBroker) []string {
	t.Helper()
	list := trickplayListOf("movies-walk-1")
	var paths []string
	for index := 0; ; index++ {
		payload, held := broker.retainedOn(list.itemTopic(defaultTopicBase, index))
		if !held {
			return paths
		}
		var item workItem
		if err := json.Unmarshal(payload, &item); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, item.Path)
	}
}

// A gap of five videos: two that arrived in the same second, one before
// them, one after, and one the arrival fact could not stamp.
var arrivedGap = []arrivedVideo{
	{path: "A Film (2000)/A Film (2000).mkv", arrived: 1000},
	{path: "D Film (2003)/D Film (2003).mkv", arrived: 3000},
	{path: "E Film (2004)/E Film (2004).mkv"},
	{path: "C Film (2002)/C Film (2002).mkv", arrived: 2000},
	{path: "B Film (2001)/B Film (2001).mkv", arrived: 3000},
}

// The whole of that gap in the order every list takes it: newest arrival
// first, path order within one second, and the unstamped video last.
var newestFirst = []string{"B Film (2001)/B Film (2001).mkv", "D Film (2003)/D Film (2003).mkv",
	"C Film (2002)/C Film (2002).mkv", "A Film (2000)/A Film (2000).mkv", "E Film (2004)/E Film (2004).mkv"}

// Every list takes the gap newest arrival first, so an import does not wait
// behind the backlog. With no videosPerJob the list is the whole gap, and
// with one it is that many of the newest. The gap the Library's status
// counts stays the whole gap either way.
func TestTheListTakesAtMostVideosPerJob(t *testing.T) {
	cases := []struct {
		name   string
		perJob int
		want   []string
	}{
		{name: "unset", want: newestFirst},
		{name: "shorter than the gap", perJob: 3, want: newestFirst[:3]},
		{name: "longer than the gap", perJob: 10, want: newestFirst},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				catalog := arrivedGapCatalog(t, arrivedGap...)
				broker := newRetainBroker(t)
				run := listingJob(t, catalog, broker.dial)
				run.listLengths = map[string]int{factTrickplay: one.perJob}
				done := make(chan error, 1)
				go func() { done <- run.runJob(t.Context()) }()

				if err := <-done; err != nil {
					t.Fatal(err)
				}

				if got := publishedPaths(t, broker); strings.Join(got, "|") != strings.Join(one.want, "|") {
					t.Errorf("list = %q, want %q", got, one.want)
				}
				count, _ := broker.retainedOn(trickplayListOf("movies-walk-1").countTopic(defaultTopicBase))
				if string(count) != strconv.Itoa(len(one.want)) {
					t.Errorf("count = %q, want %d", count, len(one.want))
				}
				gaps, err := catalog.gapCounts(t.Context(), "house/movies", testNow, reopenTimes{})
				if err != nil {
					t.Fatal(err)
				}
				if gaps[factTrickplay] != len(arrivedGap) {
					t.Errorf("the trickplay gap counts %d, want the whole gap of %d", gaps[factTrickplay],
						len(arrivedGap))
				}
			})
		})
	}
}
