package main

import (
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	songName = "practice-2026-12-21-190110"
	songKey  = namespace + "/" + songName

	// These are the values of recorder/testdata/report.json.
	sessionDirectory = "practice-room/2026-12-21-1915"
	sessionFrames    = 354780000
)

func forSong(r *recording.Recording) { r.Spec.Song = songName }

// harbor is a Song with one take of the session tuesday-practice, and a take
// that somebody threw away.
func harbor(changes ...func(*recording.Song)) recording.Song {
	frames := int64(2_304_000)
	reel := recording.TakeRecording{Name: recordingName, UID: recordingUID}
	song := recording.Song{
		Metadata: recording.Metadata{Name: songName, Namespace: namespace, UID: "9d3c"},
		Spec: recording.SongSpec{
			Recorder: recorderName, SampleRate: 48_000, Title: "Harbor Lights",
			Layers: []recording.Layer{{ID: "l1", Name: "kick", Take: "t2"}},
			Takes: []recording.Take{
				{ID: "t1", Number: 1, Layer: "l1", Inputs: []string{"kick"}, Recording: reel, From: 0, Frames: &frames, ThrownAway: true},
				{ID: "t2", Number: 2, Layer: "l1", Inputs: []string{"kick"}, Recording: reel, From: 4_800_000, Frames: &frames},
			},
		},
	}
	for _, change := range changes {
		change(&song)
	}
	return song
}

func (w *world) song(t *testing.T) recording.Song {
	t.Helper()
	return stored[recording.Song](t, w.api, songsKind, songKey)
}

func (w *world) expectFiles(t *testing.T, want ...recording.SongRecording) {
	t.Helper()
	if got := w.song(t).Status.Recordings; !slices.EqualFunc(got, want, func(a, b recording.SongRecording) bool { return reflect.DeepEqual(a, b) }) {
		t.Errorf("the song has the recordings %s, want %s", marshaled(t, got), marshaled(t, want))
	}
}

func TestASongKnowsWhereItsTakesAre(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		files := recording.SongRecording{Name: recordingName, UID: recordingUID, StartedAt: new(w.recording(t).Status.StartedAt.UTC()), SampleRate: 48_000}
		w.expectFiles(t, files)

		w.disarm()
		files.Frames = 48_128 // what the recorder said last
		w.expectFiles(t, files)

		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		files.Frames, files.Archive = sessionFrames, &recording.SongArchive{ClaimName: archiveClaim, Directory: sessionDirectory}
		w.expectFiles(t, files)
		expectNothingPruned(t, clone(w.song(t)))
		expectNothingPruned(t, clone(w.recording(t)))

		w.wait(time.Hour)
		if got := w.api.count("status songs"); got != 4 {
			t.Errorf("the operator wrote the song's status %d times, want 4", got)
		}
		w.delete()
		w.gone(t)
		w.wait(second)
		w.expectFiles(t, files)
	})
}

// A deletion while the archive's Job runs removes the Recording in the same pass
// that learns the directory.
func TestADeletedSessionLeavesItsDirectoryInTheSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		w.delete()
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		w.gone(t)
		song := w.song(t)
		if held := song.Recording(recordingUID); held == nil || held.Archive == nil || held.Archive.Directory != sessionDirectory {
			t.Errorf("the song has %s, want the directory of the files", marshaled(t, song.Status))
		}
	})
}

// The audio of a discarded session is gone, and with it the entry.
func TestADiscardedSessionLeavesTheSong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		w.cluster.runs = []jobRun{{message: readTestdata(t, "report-discard.json")}}
		w.annotate(annotationDiscardAudio, "true")
		w.delete()
		w.wait(second)
		w.gone(t)
		w.expectFiles(t)
	})
}

// A Song that can't be written is no reason to keep a Recording for good.
func TestASongHoldsADeletionOnlyForAMoment(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.unanswered[songsKind] = true
		w.record(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.delete()
		if !w.api.exists(recordingsKind, recordingKey) {
			t.Error("the Recording is gone before the operator read the Songs")
		}
		w.wait(songPatience + time.Minute)
		w.gone(t)
	})
}

func TestTheSessionOfASong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.expectSessionArchived(t)
		if song := w.session(t).Song; song == nil || song.Title != "Harbor Lights" || len(song.Takes) != 1 || song.Takes[0].ID != "t2" || !song.Takes[0].Plays {
			t.Errorf("the archive's session file has the song %+v, want the take that is left", song)
		}
	})
}

// The sound matters more than the names of the takes.
func TestNoFaultOfASongKeepsASessionFromTheArchive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
	}{
		{"no Song", func(*world) {}},
		{"no kind Song", func(w *world) { w.api.missing[songsKind] = true }},
		{"no access", func(w *world) { w.api.forbidden[songsKind] = true }},
		{"a Song without a take of it", func(w *world) { w.api.put(songsKind, harbor(func(s *recording.Song) { s.Spec.Takes = nil })) }},
		{"a Song that doesn't fit", func(w *world) {
			w.api.put(songsKind, harbor(func(s *recording.Song) { s.Spec.Layers[0].Name = string(make([]byte, maxSessionSong)) }))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w)
				w.record(t, forSong)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
				w.cluster.runs = []jobRun{archives(t)}
				w.disarm()
				w.expectSessionArchived(t)
				if song := w.session(t).Song; song != nil {
					t.Errorf("the session file has the song %+v, want none", song)
				}
			})
		})
	}
}

// studio-control writes the chords of the takes into the same status.
func TestTheOperatorLeavesTheChordsOfASong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		want := []recording.TakeChords{{Take: "t1", Inputs: []string{"guitar"}, Chords: []recording.TakeChord{{Name: "Am", Frames: 48_000}}}}
		w.api.edit(songsKind, songKey, func(s object) { s["status"].(object)["chords"] = want })
		w.disarm()
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		held := w.song(t).Status
		if held.Recordings[0].Archive == nil || !reflect.DeepEqual(held.Chords, want) {
			t.Errorf("the status is %+v, want the archive and the chords", held)
		}
	})
}

// Every key of the song screen writes the Song.
func TestAnEditOfASongWritesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong)
		before := w.api.count("")
		w.api.edit(songsKind, songKey, func(s object) { s["spec"].(object)["title"] = "Harbor Lights, slow" })
		w.wait(second)
		if got := w.api.count(""); got != before {
			t.Errorf("the operator wrote %d times, want never", got-before)
		}
	})
}
