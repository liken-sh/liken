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

// backing returns the song of the last line.
func (r *room) backing(t *testing.T) picturedBacking {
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
func TestTheExamplesOfTheBackingTrack(t *testing.T) {
	t.Parallel()
	says := func(line int) func(*testing.T, *room) {
		return func(_ *testing.T, r *room) { r.recorders.splitter.says(line) }
	}
	cases := []struct {
		file string
		act  func(*testing.T, *room)
	}{
		{"ready-play-along", says(backingLinePlaying)},
		{"ready-play-along-silent", says(backingLineSilent)},
		{"ready-play-along-starting", says(backingLineStarting)},
		{"ready-play-along-late", says(backingLineLate)},
		{"ready-play-along-loading", says(backingLineLoading)},
		{"ready-play-along-failed", says(backingLineFailed)},
		{"page-main-direct", says(backingLineDirect)},
		{"recording-play-along", func(t *testing.T, r *room) {
			says(backingLinePlaying)(t, r)
			r.startSession()
			r.saveBacking()
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			want := clone(readExample(t, c.file+".json").PlayAlong)
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t, leavesOut("vocals", "guitar"))
				c.act(t, r)
				wait(100 * time.Millisecond)
				got := clone(r.backing(t))
				if !reflect.DeepEqual(got, want) {
					t.Errorf("the song is\n%v\nwant\n%v", got, want)
				}
			})
		})
	}
}

// saveBacking lets the recorder of the session's song capture audio.
func (r *room) saveBacking() {
	r.recorders.change(func() { r.recorders.backing = r.recorders.lines[lineCapturing] })
	wait(second)
}

// expectLeft checks in how many seconds the last line says that the song is heard.
// The line can be a second old. A negative number means that it says none.
func (r *room) expectLeft(t *testing.T, want float64) {
	t.Helper()
	got := r.backing(t).Left
	if got == nil && want < 0 {
		return
	}
	if got == nil || want < 0 || *got < want-0.11 || *got > want+1.01 {
		t.Errorf("the line is %s, want %.1f seconds left", r.line(t), want)
	}
}

func startingAfter(delay float64) string {
	return backingLine(object{"state": backingStarting, "delay": delay})
}

func TestTheSecondsUntilASongIsHeard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		say := func(line string) { s.change(func() { s.current = line }); wait(100 * time.Millisecond) }
		say(startingAfter(8))
		r.expectLeft(t, 7.9)
		wait(3 * second)
		r.expectLeft(t, 4.9)
		say(startingAfter(10))
		r.expectLeft(t, 6.8)
		wait(6700 * time.Millisecond)
		r.expectLeft(t, 0.1)
		wait(2 * second)
		r.expectLeft(t, 0)
		say(backingLine(object{"state": backingLate}))
		r.expectLeft(t, -1)
		say(startingAfter(12))
		r.expectLeft(t, 0.1)
		say(backingLine(object{"state": "playing", "delay": 10}))
		r.expectLeft(t, -1)
		say(backingLine(object{}))
		say(startingAfter(8))
		r.expectLeft(t, 7.9)
	})
}

// Nobody told a new control when the song began, so it says only the delay.
func TestAControlThatStartsDuringTheWaitSaysNoSeconds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		s.change(func() { s.down = true })
		wait(2 * second)
		s.change(func() { s.current, s.down = startingAfter(8), false })
		wait(5 * second)
		if got := r.backing(t); got.State != backingStarting || got.Delay == nil {
			t.Fatalf("the line is %s, want a song that starts", r.line(t))
		}
		r.expectLeft(t, -1)
	})
}

// Green means that somebody can hear the song again later.
func TestTheBackingTrackIsSavedOnlyWhileARecorderSavesIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*room)
		want bool
	}{
		{"no session", func(*room) {}, false},
		{"a session without the song", (*room).startSession, false},
		{"a session with the song", func(r *room) {
			r.startSession()
			r.saveBacking()
		}, true},
		{"a session that ended", func(r *room) {
			r.startSession()
			r.saveBacking()
			r.tap()
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t)
				c.act(r)
				wait(second)
				if got := r.backing(t); got.Saved != c.want {
					t.Errorf("saved is %v, want %v", got.Saved, c.want)
				}
			})
		})
	}
}

func TestWhatTheScreenSaysWithoutASplitter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(*testing.T, *room)
		state string
		words string
	}{
		{"a playback that is missing", func(_ *testing.T, r *room) {
			r.addPhone(func(s *studio.Studio) { s.Spec.BackingTracks[0].Playback = "" })
		}, backingFailed, "can't come back to the mixer"},
		{"a splitter that restarts", func(_ *testing.T, r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.down = true })
		}, backingLoading, ""},
		{"a splitter that stays away", func(_ *testing.T, r *room) {
			r.recorders.splitter.change(func() { r.recorders.splitter.down = true })
			wait(splitterPatience + second)
		}, backingFailed, "The splitter isn't responding"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t, leavesOut("vocals"))
				c.act(t, r)
				wait(2 * second)
				got := r.backing(t)
				if got.State != c.state || !strings.Contains(got.Message, c.words) || c.words == "" && got.Message != "" {
					t.Errorf("the song is %+v, want %s with %q", got, c.state, c.words)
				}
				if len(got.Parts) != 6 || got.Parts[0] != (picturedBackingPart{Name: "vocals", Key: "V", Out: true}) {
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
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		s.change(func() { s.hangs = true })
		r.typeLetter("v")
		wait(second)
		r.expectWithout(t, "vocals")
		if part := r.backing(t).Parts[0]; part.Name != "vocals" || part.Out {
			t.Errorf("the screen shows %+v, want vocals that are still heard", part)
		}
		s.change(func() { s.hangs = false })
		wait(withoutTimeout + withoutRetry + second)
		if part := r.backing(t).Parts[0]; !part.Out {
			t.Errorf("the screen shows %+v, want it out", part)
		}
	})
}

// The operator has nothing to do when a key takes a part out.
func TestAPartThatIsOutIsNoNewsForTheOperator(t *testing.T) {
	t.Parallel()
	before, errBefore := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":false}]}`))
	after, errAfter := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":true}]}`))
	if errBefore != nil || errAfter != nil || before.differs(after) {
		t.Errorf("a change from %+v to %+v wakes the operator (%v, %v)", before, after, errBefore, errAfter)
	}
}

// The screen shows only the name of a part without a key.
func TestAPartWithoutALetterHasNoKeyOnTheScreen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		s.change(func() {
			s.current = backingLine(object{"parts": []any{object{"name": "strings", "key": "t"}, object{"name": "synth", "key": "s"}, object{"name": "digit", "key": "1"}, object{"name": "none"}}})
		})
		wait(second)
		want := []picturedBackingPart{{Name: "strings", Key: "T"}, {Name: "synth"}, {Name: "digit"}, {Name: "none"}}
		if got := r.backing(t).Parts; !slices.Equal(got, want) {
			t.Errorf("the parts are %+v, want %+v", got, want)
		}
	})
}

// The screen shows the message as it is, so it says by itself that nobody hears
// the song. The splitter's own words don't.
func TestTheMessageOfABackingTrackThatFailed(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, said, want string }{
		{"a cause", "PipeWire has no node named mixer", "Can't play the song. PipeWire has no node named mixer"},
		{"a step that failed", "reading /model/model.json: No such file", "Can't play the song: reading /model/model.json: No such file"},
		{"a cause with an article", "The PipeWire client can't start", "Can't play the song. The PipeWire client can't start"},
		{"no cause", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBackingRoom(t)
				s := r.recorders.splitter
				s.change(func() { s.current = backingLine(object{"state": backingFailed, "message": c.said}) })
				wait(second)
				if got := r.backing(t); got.State != backingFailed || got.Message != c.want {
					t.Errorf("the song is %+v, want failed with %q", got, c.want)
				}
			})
		})
	}
}

// A line with tracks and without the song would move the rows of the screen.
func TestTheBackingTrackStaysWhileTheSessionIsUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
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
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.addPhone() })
		if strings.Contains(r.line(t), "playAlong") {
			t.Errorf("the line is %s, want nothing about a song", r.line(t))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		r.api.server.SetDown(true)
		wait(2 * second)
		r.expectPicture(t, stateUnknown)
		if r.picture(t).PlayAlong != nil {
			t.Errorf("the line is %s, want nothing about a song that nobody knows", r.line(t))
		}
	})
}

// backingLine returns a silent line of the splitter with other values.
func backingLine(changes object) string {
	line := object{"state": "silent", "model": "htdemucs_6s", "parts": []any{object{"name": "vocals", "key": "v"}}}
	merge(line, changes)
	body, _ := json.Marshal(line)
	return string(body)
}

// The splitter sends up to twenty lines a second, and a screen that gets fewer
// must not lose the highest level.
func TestTheLevelOfTheBackingTrackIsTheHighestSinceTheLineBefore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t)
		s := r.recorders.splitter
		for _, level := range []float64{-30, -6, -30} {
			s.change(func() {
				s.current = backingLine(object{"state": "playing", "heard": object{"left": level, "right": nil}})
			})
			wait(5 * time.Millisecond)
		}
		wait(lineGap)
		heard := r.backing(t).Heard
		if heard == nil || heard.Left == nil || *heard.Left != -6 || heard.Right != nil {
			t.Errorf("the level is %s, want -6 on the left and silence on the right", r.line(t))
		}
	})
}

// A song from a phone sounds like any other sound that isn't an instrument.
func TestABackingTrackKeepsALitScreenOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t, darkAfter("1m"))
		s := r.recorders.splitter
		s.says(backingLinePlaying)
		wait(5 * time.Minute)
		r.expectLit(t, stateReady)
		s.says(backingLineSilent)
		wait(time.Minute + 2*second)
		r.expectDark(t)
		s.says(backingLinePlaying)
		wait(time.Minute)
		r.expectDark(t)
	})
}

func TestAFailedSplitterLightsNoScreen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBackingRoom(t, darkAfter("1m"))
		wait(2 * time.Minute)
		r.expectDark(t)
		r.recorders.splitter.says(backingLineFailed)
		wait(5 * second)
		r.expectDark(t)
	})
}
