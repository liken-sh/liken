package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The recorder reads this file, and its own example is the same one.
func TestTheSessionFileOfTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		got, want := w.session(t), sessionFile{}
		if err := json.Unmarshal([]byte(readTestdata(t, "session-play-along.json")), &want); err != nil {
			t.Fatalf("decoding the recorder's example: %v", err)
		}
		if len(got.Without) != 1 || !slices.Equal(got.Without[0].Parts, []string{"vocals"}) {
			t.Errorf("the file has the choices %+v, want the one from the start", got.Without)
		}
		got.Without, want.Without = nil, nil
		want.Groups, want.Markers = []recording.Group{}, []recording.Marker{}
		if got, want := fmt.Sprintf("%+v", clone(got)), fmt.Sprintf("%+v", clone(want)); got != want {
			t.Errorf("the file is\n%s\nwant\n%s", got, want)
		}
	})
}

// A recorder of an earlier release can't read a gap log with a clock, so the
// other sessions keep a log that it can.
func TestOnlyASessionWithASongLogsItsClock(t *testing.T) {
	t.Parallel()
	plain := tuesdayPractice()
	plain.Status.Snapshot = &recording.Snapshot{}
	with := tuesdayPractice(withBacking)
	with.Status.Snapshot = &recording.Snapshot{PlayAlong: &recording.BackingSource{}}
	layered := tuesdayPractice(forSong)
	layered.Status.Snapshot = &recording.Snapshot{}
	for _, c := range []struct {
		name string
		of   recording.Recording
		want bool
	}{{"without a song", plain, false}, {"with a backing track", with, true}, {"with a song in layers", layered, true}} {
		t.Run(c.name, func(t *testing.T) {
			body, err := json.Marshal(recorderSession(&c.of, nil))
			if err != nil {
				t.Fatalf("encoding the session file: %v", err)
			}
			if got := strings.Contains(string(body), `,"logClock":true}`); got != c.want {
				t.Errorf("the session file is %s, want logClock in it: %t", body, c.want)
			}
		})
	}
}

func TestTheStatusHasEachChoiceOfParts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		start := w.recording(t).Status.PlayAlong.Without[0].Time
		for _, without := range [][]any{{"guitar", "vocals"}, {}} {
			w.wait(time.Minute)
			w.choose(without...)
			w.wait(second)
		}
		w.restart(t)
		var got []string
		for _, each := range w.recording(t).Status.PlayAlong.Without {
			got = append(got, fmt.Sprintf("%d %s", int(each.Time.Sub(start).Minutes()), strings.Join(each.Parts, "+")))
		}
		if want := []string{"0 vocals", "1 vocals+guitar", "2 "}; !slices.Equal(got, want) {
			t.Errorf("the choices are %q, want %q", got, want)
		}
	})
}

// A song that can't be saved is no reason to wait.
// choose changes the parts that are out, as the keys do.
func (w *world) choose(parts ...any) {
	w.api.edit(recordersKind, practiceKey, func(r object) {
		r["spec"].(object)["playAlong"].(object)["without"] = append([]any{}, parts...)
	})
}

// The keys are letters, so a person can type something else on them, such as
// a password.
func TestWhatSomebodyTypesIsntInTheStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.wait(time.Minute)
		for _, parts := range [][]any{{}, {"guitar"}, {"guitar", "vocals"}, {"vocals"}, {}, {"vocals"}, {"guitar"}} {
			w.choose(parts...)
			w.wait(200 * time.Millisecond)
		}
		w.wait(time.Minute)
		var got []string
		for _, each := range w.recording(t).Status.PlayAlong.Without {
			got = append(got, strings.Join(each.Parts, "+"))
		}
		if want := []string{"vocals", "guitar"}; !slices.Equal(got, want) {
			t.Errorf("the status has the choices %q, want %q", got, want)
		}
	})
}

func TestAChoiceThatIsTakenBackAtOnceIsntInTheStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.choose()
		w.wait(second)
		w.choose("vocals")
		w.wait(second)
		if got := w.recording(t).Status.PlayAlong.Without; len(got) != 1 {
			t.Errorf("the status has the choices %+v, want the one from the start", got)
		}
	})
}

func TestASessionStartsWithoutItsBackingTrack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		offer func(*world)
		words string
	}{
		{"no Recorder", func(*world) {}, "has no Recorder named practice"},
		{"no splitter", func(w *world) { w.offerBacking(func(r *recording.Recorder) { r.Status.PlayAlong = nil }) }, "wasn't ready"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.offer(w)
				w.record(t, withBacking)
				w.offerBacking()
				w.wait(time.Minute)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				expect(t, r, conditionPlayAlongCaptured, conditions.False, reasonSplitterNotReady, c.words)
				if w.api.exists(podsKind, backingKey) {
					t.Error("the song has a pod, want none in this session")
				}
				w.cluster.runs = []jobRun{archives(t)}
				w.disarm()
				w.expectSessionArchived(t)
				if got := w.commands(); got != "archive" {
					t.Errorf("the Jobs ran %q, want only the session's", got)
				}
			})
		})
	}
}

func TestTheTracksOfABackingTrack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		parts []string
		want  string
	}{
		{"two parts", []string{"vocals", "drums"}, "1 song-left 2 song-right 3 vocals-left 4 vocals-right 5 drums-left 6 drums-right"},
		{"a name that no file can have", []string{"../vocals", "drums"}, "1 song-left 2 song-right 5 drums-left 6 drums-right"},
		{"a name that comes twice", []string{"drums", "drums", "song"}, "1 song-left 2 song-right 3 drums-left 4 drums-right"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, track := range backingTracks(&recording.BackingSource{Parts: c.parts}) {
				got = append(got, fmt.Sprint(track.Number), track.Name)
			}
			if joined := strings.Join(got, " "); joined != c.want {
				t.Errorf("got %q, want %q", joined, c.want)
			}
		})
	}
}

func TestTheSchemaKeepsWhatTheOperatorWritesAboutABackingTrack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		backing func(*testing.T) jobRun
	}{{"archived", archivesBacking}, {"failed", func(*testing.T) jobRun { return failsToCopy() }}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordBacking(t)
				w.cluster.runs = []jobRun{archives(t), c.backing(t)}
				w.disarm()
				expectNothingPruned(t, clone(w.recording(t)))
			})
		})
	}
}

func TestTheBackingTrackOfARecordingCantChange(t *testing.T) {
	t.Parallel()
	const with = minimalSpec + ", playAlong: {recorder: practice}"
	cases := []struct{ name, before, after, want string }{
		{"the same", with, with, ""},
		{"another", with, minimalSpec + ", playAlong: {recorder: other}", "playAlong can't change"},
		{"added", minimalSpec, with, "playAlong can't change"},
		{"removed", with, minimalSpec, "playAlong can't change"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expectErrors(t, validateObject(t, withSpecYAML(t, "{"+c.after+"}"), withSpecYAML(t, "{"+c.before+"}")), c.want)
		})
	}
}

func TestTheKeyStartsASessionWithTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.startSession()
		var got []*recording.BackingOf
		r.api.mu.Lock()
		for _, each := range r.api.objects[recordingsKind] {
			got = append(got, convert[recording.Recording](t, each).Spec.PlayAlong)
		}
		r.api.mu.Unlock()
		if len(got) != 1 || got[0] == nil || got[0].Recorder != recorderName {
			t.Errorf("the Recordings have the songs %+v, want one of the Recorder %s", got, recorderName)
		}
	})
}
