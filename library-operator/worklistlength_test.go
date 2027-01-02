package main

// How many videos one list for a worker takes: the videosPerJob field of each
// heavy fact's block.

import (
	"encoding/json"
	"testing"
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
