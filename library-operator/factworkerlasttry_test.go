package main

// The last try of a worker's index: a video whose every pod dies before it
// writes an attempt, such as a decode the kernel kills for memory, must not
// lead every later list.

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Each pod of a worker reads how many pods of its index failed before it,
// from the annotation the Job controller sets.
func TestAWorkerPodReadsItsIndexFailures(t *testing.T) {
	pod := buildFactWorkerJob(trickplayMovies(), trickplayWorker, jobImages{}, testJobBus, "", enrichedRun(),
		3, testNow).Spec.Template

	held := slices.ContainsFunc(pod.Spec.Containers[0].Env, func(variable EnvVar) bool {
		return variable.Name == indexFailuresVariable && variable.ValueFrom != nil &&
			variable.ValueFrom.FieldRef.FieldPath == jobIndexFailureCountFieldPath
	})
	if !held {
		t.Errorf("env = %+v, want %s from the downward API", pod.Spec.Containers[0].Env, indexFailuresVariable)
	}
}

// The pod is the last try of its index once its index has used every retry
// the Job allows. A count it cannot read is a first try.
func TestAWorkerKnowsItsLastTry(t *testing.T) {
	cases := []struct {
		failures string
		last     bool
	}{
		{failures: ""},
		{failures: "1"},
		{failures: "2", last: true},
		{failures: "many"},
	}
	for _, test := range cases {
		t.Run("failures "+test.failures, func(t *testing.T) {
			t.Setenv(libraryFactVariable, factTrickplay)
			t.Setenv(completionIndexVariable, "0")
			t.Setenv(workListVariable, "movies-walk-1")
			t.Setenv(indexFailuresVariable, test.failures)

			work, err := newFactWorkerRun(&bytes.Buffer{})

			if err != nil {
				t.Fatal(err)
			}
			if work.lastTry != test.last {
				t.Errorf("last try = %v, want %v", work.lastTry, test.last)
			}
		})
	}
}

// A worker whose work dies with the pod, before it records anything.
var dyingWorker = factWorker{fact: factTrickplay, work: func(context.Context, *factWorkerRun, workItem) {}}

// Two films on the volume and in the trickplay gap: one that arrived long
// ago, and the newest, which every pod of its index dies on.
const (
	olderFilm = "Old Harbour (1950)/Old Harbour (1950).mkv"
	dyingFilm = "Last Light (2024)/Last Light (2024).mkv"
)

// The trickplay gap the catalog holds after the pod at the dying film's index
// ran and its folder was walked again, newest first.
func gapAfterTheDyingPod(t *testing.T, lastTry bool) []string {
	t.Helper()
	root := t.TempDir()
	items := []workItem{
		listedVideo(t, root, dyingFilm, "video", time.Time{}),
		listedVideo(t, root, olderFilm, "video", time.Time{}),
	}
	work, _ := listWorker(t, dyingWorker, libraryKindMovies, root, items, 0)
	work.lastTry = lastTry
	webhooks := recordWebhooks(t, work, http.StatusNoContent)
	if err := work.work(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := webhooks.named(); len(got) == 0 || got[0] != filepath.Dir(dyingFilm) {
		t.Fatalf("rescans named %v, want the dying film's folder", got)
	}

	catalog := arrivedGapCatalog(t, arrivedVideo{path: olderFilm, arrived: 1000},
		arrivedVideo{path: dyingFilm, arrived: 5000})
	walked := walkMovies(root, "house/movies", nil)
	if _, err := catalog.UpsertAttempts(t.Context(), walked.attempts); err != nil {
		t.Fatal(err)
	}
	gap, err := catalog.workItems(t.Context(), factTrickplay, "house/movies", time.Now().UTC(), reopenTime{})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, item := range gap {
		paths = append(paths, item.Path)
	}
	return paths
}

// Before the last try the newest video still leads, because a later pod may
// answer it. On the last try the pod records an error before the work and
// asks for the rescan that reads it, so once the pod has died the list leads
// with the rest of the backlog, and the video waits out an error's window.
func TestAVideoThatKillsEveryTryDoesNotLeadTheNextList(t *testing.T) {
	cases := []struct {
		name    string
		lastTry bool
		want    []string
	}{
		{name: "a retry", want: []string{dyingFilm, olderFilm}},
		{name: "the last try", lastTry: true, want: []string{olderFilm}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := gapAfterTheDyingPod(t, test.lastTry); !slices.Equal(got, test.want) {
				t.Errorf("gap = %v, want %v", got, test.want)
			}
		})
	}
}
