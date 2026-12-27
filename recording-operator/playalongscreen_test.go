package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// song returns the song of the last line.
func (r *room) song(t *testing.T) picturedSong {
	t.Helper()
	got := r.picture(t).PlayAlong
	if got == nil {
		t.Fatalf("the line is %s, want one with playAlong", r.line(t))
	}
	return *got
}

// leavesOut is a Recorder in which somebody chose some parts.
func leavesOut(parts ...any) func(*world) {
	return func(w *world) {
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["playAlong"].(object)["without"] = parts })
	}
}

// The song in each example of the screen is what a room shows.
func TestTheExamplesOfTheSong(t *testing.T) {
	says := func(line int) func(*testing.T, *room) {
		return func(_ *testing.T, r *room) { r.recorders.splitter.says(line) }
	}
	cases := []struct {
		file string
		act  func(*testing.T, *room)
	}{
		{"ready-play-along", says(songLinePlaying)},
		{"ready-play-along-silent", says(songLineSilent)},
		{"ready-play-along-starting", says(songLineStarting)},
		{"ready-play-along-late", says(songLineLate)},
		{"ready-play-along-loading", says(songLineLoading)},
		{"ready-play-along-failed", says(songLineFailed)},
		{"recording-play-along", func(t *testing.T, r *room) {
			says(songLinePlaying)(t, r)
			r.startSession()
			r.saveSong()
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			want := clone(readExample(t, c.file+".json").PlayAlong)
			synctest.Test(t, func(t *testing.T) {
				r := newSongRoom(t, leavesOut("vocals", "guitar"))
				c.act(t, r)
				wait(100 * time.Millisecond)
				got := clone(r.song(t))
				if !reflect.DeepEqual(got, want) {
					t.Errorf("the song is\n%v\nwant\n%v", got, want)
				}
			})
		})
	}
}

// saveSong lets the recorder of the session's song capture audio.
func (r *room) saveSong() {
	r.recorders.change(func() { r.recorders.song = r.recorders.lines[lineCapturing] })
	wait(second)
}

// Green means that somebody can hear the song again later.
func TestTheSongIsSavedOnlyWhileARecorderSavesIt(t *testing.T) {
	cases := []struct {
		name string
		act  func(*room)
		want bool
	}{
		{"no session", func(*room) {}, false},
		{"a session without the song", (*room).startSession, false},
		{"a session with the song", func(r *room) {
			r.startSession()
			r.saveSong()
		}, true},
		{"a session that ended", func(r *room) {
			r.startSession()
			r.saveSong()
			r.tap()
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newSongRoom(t)
				c.act(r)
				wait(second)
				if got := r.song(t); got.Saved != c.want {
					t.Errorf("saved is %v, want %v", got.Saved, c.want)
				}
			})
		})
	}
}

func TestWhatTheScreenSaysWithoutASplitter(t *testing.T) {
	cases := []struct {
		name  string
		act   func(*testing.T, *room)
		state string
		words string
	}{
		{"a return that is missing", func(_ *testing.T, r *room) {
			r.addPhone(func(s *studio.Studio) { s.Spec.BackingTracks[0].Returns, s.Status.BackingTracks[0].Returns = nil, nil })
		}, songFailed, "can't come back to the mixer"},
		{"a splitter that restarts", func(_ *testing.T, r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.down = true })
		}, songLoading, ""},
		{"a splitter that stays away", func(_ *testing.T, r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.down = true })
			wait(splitterPatience + second)
		}, songFailed, "The splitter doesn't answer, so the keys can't change the song"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newSongRoom(t, leavesOut("vocals"))
				c.act(t, r)
				wait(2 * second)
				got := r.song(t)
				if got.State != c.state || !strings.Contains(got.Message, c.words) || c.words == "" && got.Message != "" {
					t.Errorf("the song is %+v, want %s with %q", got, c.state, c.words)
				}
				if len(got.Parts) != 6 || got.Parts[0] != (picturedSongPart{Name: "vocals", Key: "V", Out: true}) {
					t.Errorf("the parts are %+v, want the ones in the status, or the rows of the screen move", got.Parts)
				}
				if sent, space := r.lettersSent(); sent != "" || !space {
					t.Errorf("the keyboard sends the letters %q, and the space bar is %v, want only the space bar", sent, space)
				}
				r.expectPicture(t, stateReady)
				if message := r.picture(t).Message; message != "" {
					t.Errorf("the page has the message %q, want it only at the song", message)
				}
			})
		})
	}
}

// The Recorder has the choice at once, and the player hears it only when the
// splitter has it too.
func TestAPartIsOutWhenTheSplitterSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t)
		s := r.recorders.splitter
		s.change(func() { s.hangs = true })
		r.typeLetter("v")
		wait(second)
		r.expectWithout(t, "vocals")
		if part := r.song(t).Parts[0]; part.Name != "vocals" || part.Out {
			t.Errorf("the screen shows %+v, want vocals that are still heard", part)
		}
		s.change(func() { s.hangs = false })
		wait(withoutTimeout + withoutRetry + second)
		if part := r.song(t).Parts[0]; !part.Out {
			t.Errorf("the screen shows %+v, want it out", part)
		}
	})
}

// The operator has nothing to do when a key takes a part out.
func TestAPartThatIsOutIsNoNewsForTheOperator(t *testing.T) {
	before, errBefore := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":false}]}`))
	after, errAfter := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":true}]}`))
	if errBefore != nil || errAfter != nil || before.differs(after) {
		t.Errorf("a change from %+v to %+v wakes the operator (%v, %v)", before, after, errBefore, errAfter)
	}
}

// The screen shows only the name of a part without a key.
func TestAPartWithoutALetterHasNoKeyOnTheScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t)
		s := r.recorders.splitter
		s.change(func() {
			s.current = songLine(object{"parts": []any{object{"name": "strings", "key": "s"}, object{"name": "digit", "key": "1"}, object{"name": "none"}}})
		})
		wait(second)
		want := []picturedSongPart{{Name: "strings", Key: "S"}, {Name: "digit"}, {Name: "none"}}
		if got := r.song(t).Parts; !slices.Equal(got, want) {
			t.Errorf("the parts are %+v, want %+v", got, want)
		}
	})
}

// The screen shows the message as it is, so it says by itself that nobody hears
// the song. The splitter's own words don't.
func TestTheMessageOfASongThatFailed(t *testing.T) {
	cases := []struct{ name, said, want string }{
		{"a cause", "PipeWire has no node named mixer", "The song can't be heard, because PipeWire has no node named mixer"},
		{"a step that failed", "reading /model/model.json: No such file", "The song can't be heard. The splitter says: reading /model/model.json: No such file"},
		{"a cause with an article", "The PipeWire client can't start", "The song can't be heard, because the PipeWire client can't start"},
		{"no cause", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newSongRoom(t)
				s := r.recorders.splitter
				s.change(func() { s.current = songLine(object{"state": songFailed, "message": c.said}) })
				wait(second)
				if got := r.song(t); got.State != songFailed || got.Message != c.want {
					t.Errorf("the song is %+v, want failed with %q", got, c.want)
				}
			})
		})
	}
}

// A line with tracks and without the song would move the rows of the screen.
func TestTheSongStaysWhileTheSessionIsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t)
		r.startSession()
		r.recorders.setDown(true)
		wait(capturingContact + second)
		r.expectPicture(t, stateUnknown)
		if got := r.picture(t); len(got.Tracks) == 0 || got.PlayAlong == nil || len(got.PlayAlong.Parts) != 6 {
			t.Errorf("the line is %s, want the tracks and the parts of the song", r.line(t))
		}
	})
}

func TestALineWithoutPlayAlong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.addPhone() })
		if strings.Contains(r.line(t), "playAlong") {
			t.Errorf("the line is %s, want nothing about a song", r.line(t))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t)
		r.api.server.SetDown(true)
		wait(2 * second)
		r.expectPicture(t, stateUnknown)
		if r.picture(t).PlayAlong != nil {
			t.Errorf("the line is %s, want nothing about a song that nobody knows", r.line(t))
		}
	})
}

// songLine returns a silent line of the splitter with other values.
func songLine(changes object) string {
	line := object{"state": "silent", "model": "htdemucs_6s", "parts": []any{object{"name": "vocals", "key": "v"}}}
	merge(line, changes)
	body, _ := json.Marshal(line)
	return string(body)
}

// The splitter sends up to twenty lines a second, and a screen that gets fewer
// must not lose the highest level.
func TestTheLevelOfTheSongIsTheHighestSinceTheLineBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t)
		s := r.recorders.splitter
		for _, level := range []float64{-30, -6, -30} {
			s.change(func() {
				s.current = songLine(object{"state": "playing", "heard": object{"left": level, "right": nil}})
			})
			wait(5 * time.Millisecond)
		}
		wait(lineGap)
		heard := r.song(t).Heard
		if heard == nil || heard.Left == nil || *heard.Left != -6 || heard.Right != nil {
			t.Errorf("the level is %s, want -6 on the left and silence on the right", r.line(t))
		}
	})
}

// A song from a phone sounds like any other sound that isn't an instrument.
func TestASongKeepsALitScreenOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t, darkAfter("1m"))
		s := r.recorders.splitter
		s.says(songLinePlaying)
		wait(5 * time.Minute)
		r.expectLit(t, stateReady)
		s.says(songLineSilent)
		wait(time.Minute + 2*second)
		r.expectDark(t)
		s.says(songLinePlaying)
		wait(time.Minute)
		r.expectDark(t)
	})
}

func TestAFailedSplitterLightsNoScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSongRoom(t, darkAfter("1m"))
		wait(2 * time.Minute)
		r.expectDark(t)
		r.recorders.splitter.says(songLineFailed)
		wait(5 * second)
		r.expectDark(t)
	})
}
