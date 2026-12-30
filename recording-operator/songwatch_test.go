package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
)

// follow starts the watch of a desk, as control does.
func (d *songDesk) follow(t *testing.T) *songWatch {
	t.Helper()
	config := d.api.server.Config()
	config.Transport = d.network
	watcher, err := informer.ForConfig(config)
	if err != nil {
		t.Fatalf("building the watch client: %v", err)
	}
	watch := startSongWatch(t.Context(), watcher, namespace, func() {})
	t.Cleanup(watch.done)
	wait(second)
	return watch
}

func TestTheWatchBringsTheSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		watch := d.follow(t)
		d.create(aNewSong())
		synctest.Wait()
		if songs := watch.look(d.writer); songs != kindThere {
			t.Errorf("the Songs are %s", songs)
		}
		if len(d.writer.songs) != 0 || d.writer.song(writtenName) == nil {
			t.Error("the Song doesn't come from the watch")
		}
	})
}

func TestWhatControlKnowsWithoutTheKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*fakeAPI, string)
		want kindSeen
	}{
		{"no CRD", func(a *fakeAPI, kind string) { a.missing[kind] = true }, kindMissing},
		{"no permission", func(a *fakeAPI, kind string) { a.forbidden[kind] = true }, kindUnknown},
		{"no answer", func(a *fakeAPI, kind string) { a.unanswered[kind] = true }, kindUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newSongDesk(t)
				c.act(d.api, songsKind)
				if songs := d.follow(t).look(d.writer); songs != c.want {
					t.Errorf("the Songs are %s, want %s", songs, c.want)
				}
			})
		})
	}
}

// The page keeps the song while the API server restarts.
func TestASongStaysWhileTheWatchIsBehind(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		watch := d.follow(t)
		watch.look(d.writer)
		d.api.server.SetDown(true)
		wait(5 * second)
		songs := watch.look(d.writer)
		if songs != kindUnknown || d.writer.song(writtenName) == nil {
			t.Errorf("the Songs are %s, and control has %s", songs, describe(d.writer.song(writtenName)))
		}
		d.api.server.SetDown(false)
		wait(time.Minute)
		if songs := watch.look(d.writer); songs != kindThere {
			t.Errorf("the Songs are %s after the API server came back", songs)
		}
	})
}

// A session can't be repeated, and a song can wait.
func TestTheSpaceBarRecordsWithoutTheSongs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*fakeAPI)
	}{
		{"no CRD", func(a *fakeAPI) { a.missing[songsKind], a.missing[mixersKind] = true, true }},
		{"no permission", func(a *fakeAPI) { a.forbidden[songsKind], a.forbidden[mixersKind] = true, true }},
		{"no answer", func(a *fakeAPI) { a.unanswered[songsKind], a.unanswered[mixersKind] = true, true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, func(w *world) { c.act(w.api) })
				r.expectPicture(t, stateReady)
				r.startSession()
				r.expectRecordings(t, 1, 1)
				r.expectPicture(t, stateRecording)
			})
		})
	}
}
