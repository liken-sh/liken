package main

import (
	"slices"
	"testing"
	"time"
)

// The appearances fact's gap, and the Job of its worker.

// The library every case below works on.
const appearancesLibrary = "house/movies"

// A feature with a length, whose title credits an actor with a headshot, is
// the gap: a movie of its own, and an episode through its series. A title
// whose cast has no headshot, a title with no cast, a trailer, and a video
// the probe has not reached are none of it, because no face in them can be
// named.
func TestTheAppearancesGapAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	video := func(path string, items ...string) fileRow {
		return fileRow{Path: path, Library: appearancesLibrary, Present: true, Type: fileTypeVideo,
			Role: fileRolePrimary, DurationMs: 6000000, VideoCodec: "h264", SizeBytes: 4096, Items: wholeItems(items...)}
	}
	trailer := video("A/trailers/Official Trailer.mp4", "movie:tmdb:1")
	trailer.Role = fileRoleTrailer
	unprobed := video("D/d.mkv", "movie:tmdb:4")
	unprobed.DurationMs, unprobed.VideoCodec = 0, ""
	episode := episodeID("series:tvdb:9", 1, 1)
	seed := &walkResult{
		files: []fileRow{video("A/a.mkv", "movie:tmdb:1"), video("B/b.mkv", "movie:tmdb:2"),
			video("C/c.mkv", "movie:tmdb:3"), unprobed, trailer,
			video("S/Season 01/s01e01.mkv", episode)},
		episodes: []episodeRow{{Id: episode, Library: appearancesLibrary, Kind: libraryKindSeries,
			Path: "S/Season 01/s01e01.mkv", Series: "series:tvdb:9", Season: 1, Episode: 1}},
		credits: []creditRow{
			{Library: appearancesLibrary, Item: "movie:tmdb:1", Contributor: ".contributors/ad/ada-quill", Part: creditPartActor},
			{Library: appearancesLibrary, Item: "movie:tmdb:2", Contributor: ".contributors/bo/bo-reyes", Part: creditPartActor},
			{Library: appearancesLibrary, Item: "movie:tmdb:2", Contributor: ".contributors/ad/ada-quill", Part: creditPartDirector, Billing: 1},
			{Library: appearancesLibrary, Item: "movie:tmdb:4", Contributor: ".contributors/ad/ada-quill", Part: creditPartActor},
			{Library: appearancesLibrary, Item: "series:tvdb:9", Contributor: ".contributors/ad/ada-quill", Part: creditPartActor},
		},
		contributors: []contributorRow{
			{Library: appearancesLibrary, Path: ".contributors/ad/ada-quill", Name: "Ada Quill", Headshot: true},
			{Library: appearancesLibrary, Path: ".contributors/bo/bo-reyes", Name: "Bo Reyes"},
		},
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}

	items, err := catalog.workItems(t.Context(), factAppearances, appearancesLibrary, ledgerTime, reopenTime{})
	if err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, item := range items {
		paths = append(paths, item.Path)
	}
	if want := []string{"A/a.mkv", "S/Season 01/s01e01.mkv"}; !slices.Equal(paths, want) {
		t.Errorf("gap = %v, want %v", paths, want)
	}
	if len(items) > 0 && (items[0].Size != 4096 || items[0].DurationMs != 6000000) {
		t.Errorf("item = %+v, want the size and the length the worker checks", items[0])
	}
}

// A found attempt closes the file for good, because the faces of one file do
// not change. A miss is asked again after the dated window, and an error after
// a day.
func TestAnAppearancesAttemptHoldsItsFileOutOfTheGap(t *testing.T) {
	day := 24 * time.Hour
	cases := []struct {
		name   string
		result string
		ago    time.Duration
		gap    bool
	}{
		{name: "found yesterday", result: attemptFound, ago: day},
		{name: "found two months ago", result: attemptFound, ago: 60 * day},
		{name: "nothing yesterday", result: attemptNothing, ago: day},
		{name: "nothing two months ago", result: attemptNothing, ago: 60 * day, gap: true},
		{name: "an error an hour ago", result: attemptError, ago: time.Hour},
		{name: "an error two days ago", result: attemptError, ago: 2 * day, gap: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			seed := &walkResult{
				files: []fileRow{{Path: "A/a.mkv", Library: appearancesLibrary, Present: true, Type: fileTypeVideo,
					Role: fileRolePrimary, DurationMs: 6000000, VideoCodec: "h264", Items: wholeItems("movie:tmdb:1")}},
				credits: []creditRow{{Library: appearancesLibrary, Item: "movie:tmdb:1",
					Contributor: ".contributors/ad/ada-quill", Part: creditPartActor}},
				contributors: []contributorRow{{Library: appearancesLibrary, Path: ".contributors/ad/ada-quill",
					Headshot: true}},
				attempts: []attemptRow{{Library: appearancesLibrary, Item: "A/a.mkv", Fact: factAppearances,
					At: ledgerTime.Add(-test.ago).Unix(), Result: test.result}},
			}
			if err := upsertWalk(t.Context(), catalog, seed); err != nil {
				t.Fatal(err)
			}

			gaps, err := catalog.gapCounts(t.Context(), appearancesLibrary, ledgerTime, reopenTimes{})

			if err != nil {
				t.Fatal(err)
			}
			if (gaps[factAppearances] == 1) != test.gap {
				t.Errorf("appearances gap = %d, want a gap: %v", gaps[factAppearances], test.gap)
			}
		})
	}
}

// A new encode under the old name is another file, so the walk drops the
// appearances attempt of the earlier one and the gap opens.
func TestAReplacedFileReopensTheAppearances(t *testing.T) {
	cases := []struct {
		name     string
		replaced bool
		lifted   bool
	}{
		{name: "the same file", lifted: true},
		{name: "a new encode", replaced: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			episode := seedEnrichedEpisode(t)
			writeFactLedger(t, episode.season, factAppearances, likenLedger{
				Attempts: []likenAttempt{{Path: replacedEntry, At: episode.made, Result: attemptFound}}})
			if test.replaced {
				episode.replace(t)
			}

			result := readFolder(episode.scan(), episode.series)

			if got := slices.Contains(liftedFacts(result, episode.path), factAppearances); got != test.lifted {
				t.Errorf("appearances lifted = %v, want %v", got, test.lifted)
			}
		})
	}
}

// The worker's Job runs the appearances image with the memory the measured
// runs need, an emptyDir for the GPU's kernel cache, and the GPU claim
// where the Library names a template.
func TestAnAppearancesWorkerJob(t *testing.T) {
	cases := []struct {
		name     string
		template string
	}{
		{name: "on the CPU"},
		{name: "on a GPU", template: "appearances-gpu"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Appearances = LibraryAppearances{Enabled: true, GPUResourceClaimTemplate: test.template}

			pod := buildFactWorkerJob(library, appearancesWorker,
				jobImages{programs: testProgramsImage, ffmpeg: testFFmpegImage, appearances: testAppearancesImage},
				testJobBus, "", enrichedRun(), 3, testNow).Spec.Template.Spec

			container := pod.Containers[0]
			if container.Name != factAppearances || container.Image != testAppearancesImage ||
				!slices.Equal(container.Command, []string{"/appearances", "worker"}) {
				t.Errorf("container = %s on %s running %v, want the appearances worker", container.Name,
					container.Image, container.Command)
			}
			if container.Resources.Limits["memory"] != "1536Mi" {
				t.Errorf("memory limit = %q, want 1536Mi", container.Resources.Limits["memory"])
			}
			if len(pod.Volumes) != 2 || pod.Volumes[1].EmptyDir == nil ||
				!slices.ContainsFunc(container.VolumeMounts, func(m VolumeMount) bool {
					return m.Name == pod.Volumes[1].Name && m.MountPath == appearancesScratch
				}) {
				t.Errorf("volumes = %+v mounted at %+v, want the scratch emptyDir at %s",
					pod.Volumes, container.VolumeMounts, appearancesScratch)
			}
			claimed := len(pod.ResourceClaims) == 1 && pod.ResourceClaims[0].ResourceClaimTemplateName == "appearances-gpu"
			if claimed != (test.template != "") {
				t.Errorf("claims = %+v, want the appearances template: %v", pod.ResourceClaims, test.template != "")
			}
		})
	}
}
