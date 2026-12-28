package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// follow starts the watches of a desk, as control does.
func (d *songDesk) follow(t *testing.T) *songWatches {
	t.Helper()
	config := d.api.server.Config()
	config.Transport = d.network
	watcher, err := informer.ForConfig(config)
	if err != nil {
		t.Fatalf("building the watch client: %v", err)
	}
	watches := startSongWatches(t.Context(), watcher, namespace, func() {})
	t.Cleanup(watches.done)
	wait(second)
	return watches
}

func (d *songDesk) mutes(t *testing.T) *mutes {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	m := newMutes(ctx, d.writer.running, d.writer.client, func() {}, func(string) {})
	t.Cleanup(cancel)
	return m
}

func TestTheWatchesBringTheSongAndTheResultOfAMute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newSongDesk(t)
		muted := d.mutes(t)
		d.api.put(mixersKind, object{"metadata": object{"name": rackKey}, "status": object{}})
		watches := d.follow(t)
		d.create(aNewSong())
		muted.press(rackKey, []string{"9"}, true)
		synctest.Wait()
		id := stored[studio.Mixer](t, d.api, mixersKind, rackKey).Status.Commands.Mute["9"].ID
		d.api.edit(mixersKind, rackKey, func(m object) {
			m["status"].(object)["results"] = object{"mute": object{"9": object{"id": id, "result": studio.ResultFailed, "reason": studio.ReasonUnreachable}}}
		})
		synctest.Wait()
		if songs, mixers := watches.look(d.writer, muted); songs != kindThere || mixers != kindThere {
			t.Errorf("the Songs are %s and the Mixers %s", songs, mixers)
		}
		if len(d.writer.songs) != 0 || d.writer.song(writtenName) == nil {
			t.Error("the Song doesn't come from the watch")
		}
		if len(muted.take()) != 1 {
			t.Error("control doesn't know that the mute failed")
		}
	})
}

func TestWhatControlKnowsWithoutTheKinds(t *testing.T) {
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
				watches := d.follow(t)
				if songs, mixers := watches.look(d.writer, d.mutes(t)); songs != c.want || mixers != kindThere {
					t.Errorf("the Songs are %s and the Mixers %s, want %s and %s", songs, mixers, c.want, kindThere)
				}
			})
		})
	}
}

// The page keeps the song while the API server restarts.
func TestASongStaysWhileTheWatchIsBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := withSong(t)
		muted := d.mutes(t)
		watches := d.follow(t)
		watches.look(d.writer, muted)
		d.api.server.SetDown(true)
		wait(5 * second)
		songs, _ := watches.look(d.writer, muted)
		if songs != kindUnknown || d.writer.song(writtenName) == nil {
			t.Errorf("the Songs are %s, and control has %s", songs, describe(d.writer.song(writtenName)))
		}
		d.api.server.SetDown(false)
		wait(time.Minute)
		if songs, _ := watches.look(d.writer, muted); songs != kindThere {
			t.Errorf("the Songs are %s after the API server came back", songs)
		}
	})
}

// A session can't be repeated, and a song can wait.
func TestTheSpaceBarRecordsWithoutTheSongs(t *testing.T) {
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

func TestTheOpenSongIsTheOneOfTheSession(t *testing.T) {
	of := func(armed bool) *recording.Recording {
		r := tuesdayPractice(func(r *recording.Recording) { r.Spec.Armed, r.Spec.Song = &armed, writtenName })
		return &r
	}
	cases := []struct {
		name  string
		shown *recording.Recording
		want  string
	}{
		{"no session", nil, ""},
		{"a session", of(true), writtenName},
		{"a session that is over", of(false), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (sight{shown: c.shown}).openSong(); got != c.want {
				t.Errorf("the open song is %q, want %q", got, c.want)
			}
		})
	}
}
