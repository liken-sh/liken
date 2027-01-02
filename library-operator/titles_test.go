package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const titlesLibrary = "studio/movies"

// A main video with a length is the gap, whatever its title credits. A
// trailer and a video the probe has not reached are not.
func TestTheTitlesGapAgainstTheRealSchema(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	video := func(path string, items ...string) fileRow {
		return fileRow{Path: path, Library: titlesLibrary, Present: true, Type: fileTypeVideo,
			Role: fileRolePrimary, DurationMs: 6000000, VideoCodec: "h264", SizeBytes: 4096, Items: wholeItems(items...)}
	}
	trailer := video("A/trailers/Official Trailer.mp4", "movie:tmdb:1")
	trailer.Role = fileRoleTrailer
	unprobed := video("B/b.mkv", "movie:tmdb:2")
	unprobed.DurationMs, unprobed.VideoCodec = 0, ""
	seed := &walkResult{files: []fileRow{video("A/a.mkv", "movie:tmdb:1"), unprobed, trailer}}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}

	items, err := catalog.workItems(t.Context(), factTitles, titlesLibrary, ledgerTime, reopenTime{})
	if err != nil {
		t.Fatal(err)
	}

	if len(items) != 1 || items[0].Path != "A/a.mkv" || items[0].Size != 4096 || items[0].DurationMs != 6000000 {
		t.Errorf("gap = %+v, want the one probed main video with its size and its length", items)
	}
}

// A found attempt closes the file for good, because the text on screen in
// one file does not change. An error is asked again after a day.
func TestATitlesAttemptHoldsItsFileOutOfTheGap(t *testing.T) {
	day := 24 * time.Hour
	cases := []struct {
		name   string
		result string
		ago    time.Duration
		gap    bool
	}{
		{name: "found two months ago", result: attemptFound, ago: 60 * day},
		{name: "an error an hour ago", result: attemptError, ago: time.Hour},
		{name: "an error two days ago", result: attemptError, ago: 2 * day, gap: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			seed := &walkResult{
				files: []fileRow{{Path: "A/a.mkv", Library: titlesLibrary, Present: true, Type: fileTypeVideo,
					Role: fileRolePrimary, DurationMs: 6000000, VideoCodec: "h264", Items: wholeItems("movie:tmdb:1")}},
				attempts: []attemptRow{{Library: titlesLibrary, Item: "A/a.mkv", Fact: factTitles,
					At: ledgerTime.Add(-test.ago).Unix(), Result: test.result}},
			}
			if err := upsertWalk(t.Context(), catalog, seed); err != nil {
				t.Fatal(err)
			}

			items, err := catalog.workItems(t.Context(), factTitles, titlesLibrary, ledgerTime, reopenTime{})
			if err != nil {
				t.Fatal(err)
			}

			if (len(items) == 1) != test.gap {
				t.Errorf("gap = %+v, want the video in it: %v", items, test.gap)
			}
		})
	}
}

// A retry asks again for a read that failed before its time, inside the day
// that an error otherwise lasts, and leaves a reading that was found. A
// refresh asks again for both.
func TestARetryAndARefreshReopenATitlesAttempt(t *testing.T) {
	asked := ledgerTime.Add(-time.Minute)
	cases := []struct {
		name   string
		result string
		times  reopenTime
		gap    bool
	}{
		{name: "an error and a retry", result: attemptError, times: reopenTime{retry: asked}, gap: true},
		{name: "a reading and a retry", result: attemptFound, times: reopenTime{retry: asked}},
		{name: "an error and a refresh", result: attemptError, times: reopenTime{refresh: asked}, gap: true},
		{name: "a reading and a refresh", result: attemptFound, times: reopenTime{refresh: asked}, gap: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			seed := &walkResult{
				files: []fileRow{{Path: "A/a.mkv", Library: titlesLibrary, Present: true, Type: fileTypeVideo,
					Role: fileRolePrimary, DurationMs: 6000000, VideoCodec: "h264", Items: wholeItems("movie:tmdb:1")}},
				attempts: []attemptRow{{Library: titlesLibrary, Item: "A/a.mkv", Fact: factTitles,
					At: ledgerTime.Add(-time.Hour).Unix(), Result: test.result}},
			}
			if err := upsertWalk(t.Context(), catalog, seed); err != nil {
				t.Fatal(err)
			}

			items, err := catalog.workItems(t.Context(), factTitles, titlesLibrary, ledgerTime, test.times)
			if err != nil {
				t.Fatal(err)
			}

			if (len(items) == 1) != test.gap {
				t.Errorf("gap = %+v, want the video in it: %v", items, test.gap)
			}
		})
	}
}

// The reason an attempt keeps: the tool's stderr, cut to its end where it
// is long, and the error itself where the tool said nothing.
func TestTheReasonOfATitlesFailure(t *testing.T) {
	long := strings.Repeat("x", titlesReasonLimit) + "\ntitles: the last line"
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "the tool's words", err: &titlesFailure{err: os.ErrInvalid, stderr: "titles: no video\n"}, want: "titles: no video"},
		{name: "a long stderr", err: &titlesFailure{err: os.ErrInvalid, stderr: long}, want: long[len(long)-titlesReasonLimit:]},
		{name: "no stderr", err: &titlesFailure{pass: "read", err: os.ErrInvalid}, want: "titles read: invalid argument: "},
		{name: "another error", err: os.ErrNotExist, want: "file does not exist"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := titlesReason(test.err); got != test.want {
				t.Errorf("reason = %q, want %q", got, test.want)
			}
		})
	}
}

// The worker's Job runs the titles image, with the GPU claim where the
// Library names a template and no scratch volume.
func TestATitlesWorkerJob(t *testing.T) {
	cases := []struct {
		name     string
		template string
	}{
		{name: "in software"},
		{name: "on a render node", template: "decode"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Titles = LibraryTitles{Enabled: true, GPUResourceClaimTemplate: test.template, Parallelism: 2}

			job := buildFactWorkerJob(library, titlesWorker,
				jobImages{programs: testProgramsImage, ffmpeg: testFFmpegImage, titles: testTitlesImage},
				testJobBus, "", enrichedRun(), 3, testNow)

			pod := job.Spec.Template.Spec
			container := pod.Containers[0]
			if container.Name != factTitles || container.Image != testTitlesImage || !slices.Equal(container.Command, []string{"/titles", "worker"}) {
				t.Errorf("container = %s on %s running %v, want the titles worker", container.Name,
					container.Image, container.Command)
			}
			if container.Resources.Limits["memory"] != titlesMemoryLimit || len(pod.Volumes) != 1 {
				t.Errorf("memory limit = %q with %d volumes, want %s and the library's volume alone",
					container.Resources.Limits["memory"], len(pod.Volumes), titlesMemoryLimit)
			}
			if *job.Spec.Parallelism != 2 {
				t.Errorf("parallelism = %d, want the Library's 2", *job.Spec.Parallelism)
			}
			claimed := len(pod.ResourceClaims) == 1 && pod.ResourceClaims[0].ResourceClaimTemplateName == "decode"
			if claimed != (test.template != "") {
				t.Errorf("claims = %+v, want the template: %v", pod.ResourceClaims, test.template != "")
			}
		})
	}
}
