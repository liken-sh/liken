package main

// The connection of control to the tuner. The tests in tuner_test.go have a
// tuner that works. The tuners here are broken, or gone.

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// vocalAt is a line of a tuner whose vocal has this pitch.
func vocalAt(hertz float64) string {
	return fmt.Sprintf(`{"source":%q,"state":"listening","channels":[{"number":1,"name":"kick"},{"number":3,"name":"overhead-left"},{"number":4,"name":"overhead-right"},{"number":11,"name":"vocal","hertz":%g}],"plays":true}`+"\n", sourceName, hertz)
}

// says is a tuner that sends the same line again and again.
func says(line string, each time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, line); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			if each > 0 {
				time.Sleep(each)
			}
		}
	}
}

// saysOnce is a tuner that hangs after its first line.
func saysOnce(line string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, line)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
}

func (r *tunedRoom) tuner() *fakeTuners { return r.cluster.tuners }

func TestASteadyNoteStaysOnThePage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.tuner().says(says(vocalAt(220), 50*time.Millisecond))
		wait(second)
		for range 50 {
			r.expectPitches(t, "vocal")
			wait(100 * time.Millisecond)
		}
		if got := r.pitches(t)["vocal"]; got.Hertz != 220 || got.Note != 57 {
			t.Errorf("the pitch is %+v, want the A at 220 Hz", got)
		}
	})
}

// A dark screen has to light for a note, whatever the clock of the tuner's machine
// says. The line has no time, and one that a later release adds changes nothing.
func TestAClockThatIsBehindStillLightsTheScreen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil, darkAfter("10s"))
		wait(10 * second)
		r.expectDark(t)
		behind := strings.Replace(vocalAt(220), "{", `{"now":5.2,"playedAt":"2001-01-01T00:00:00Z",`, 1)
		r.tuner().says(says(behind, 50*time.Millisecond))
		wait(second)
		r.expectLit(t, stateReady)
		r.expectPitches(t, "vocal")
	})
}

func TestATunerThatHangsLeavesNoPitch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil, darkAfter("4s"))
		r.tuner().says(saysOnce(vocalAt(220)))
		wait(second / 10)
		r.expectPitches(t, "vocal")
		r.tuner().mu.Lock()
		r.tuner().plays = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
		r.tuner().mu.Unlock()
		wait(second + pitchContact)
		r.expectPitches(t)
		wait(4 * second)
		r.expectTuner(t, tunerStarting)
		r.expectDark(t)
		wait(10 * second)
		r.expectTuner(t, tunerFailed, "The tuner isn't working. Its pod doesn't answer")
		r.tuner().says(nil)
		wait(3 * second)
		r.expectTuner(t, tunerListening)
	})
}

// The tuner's pod ends with the mixer. A new one takes a while, and that isn't a fault.
func TestAMixerThatComesBackWaitsForANewPod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.api.put(studiosKind, practiceRoom(mixerOff))
		r.tuner().kill()
		wait(time.Minute)
		r.expectTuner(t, tunerFailed, "The tuner isn't working. ", "Turn the mixer on")
		r.api.put(studiosKind, practiceRoom())
		for range 50 {
			wait(second)
			r.expectTuner(t, tunerStarting)
		}
		wait(15 * second)
		r.expectTuner(t, tunerFailed, "The scheduler can't place the pod")
		r.tuner().revive()
		wait(2 * second)
		r.expectTuner(t, tunerListening)
		r.tuner().kill()
		wait(11 * second)
		r.expectTuner(t, tunerFailed, "The scheduler can't place the pod")
	})
}

// A machine that loses its power takes the tuner with it, in the middle of a
// note. Nothing else on the page changes, and the space bar works at once.
func TestATunerThatGoesInTheMiddle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(220, -20))
		r.expectPitches(t, "vocal")
		r.tuner().kill()
		wait(second / 10)
		r.expectPitches(t)
		r.expectTuner(t, tunerStarting)
		r.expectPicture(t, stateReady)
		r.tap()
		wait(5 * time.Millisecond)
		r.expectPicture(t, stateStarting)
		wait(11 * second)
		r.expectTuner(t, tunerFailed, "The tuner isn't working. The scheduler can't place the pod", "Insufficient cpu")
		r.tap()
		wait(second)
		r.expectRecordings(t, 1, 0)
		r.tuner().revive()
		wait(2 * second)
		r.expectTuner(t, tunerListening)
		r.expectPitches(t, "vocal")
	})
}

// Another interface of the Studio can be away for the whole evening, and a session can
// take the tuner's place then.
func TestAPodThatIsReplacedWhileTheStudioIsntReady(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(220, -20))
		r.api.put(studiosKind, practiceRoom(mixerOff))
		wait(20 * second)
		r.expectTuner(t, tunerListening)
		r.tuner().kill()
		wait(3 * second)
		r.api.put(studiosKind, practiceRoom())
		r.tuner().revive()
		wait(2 * second)
		r.expectPitches(t, "vocal")
	})
}

// A loose cable. The pod stays, and the note is back each time.
func TestAMixerThatGoesOffAndOnKeepsTheTuner(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(220, -20))
		before := r.recorder(t).Status.TunerAddress
		for range 3 {
			r.api.put(studiosKind, practiceRoom(mixerOff))
			wait(700 * time.Millisecond)
			r.api.put(studiosKind, practiceRoom())
			wait(300 * time.Millisecond)
			r.expectPitches(t, "vocal")
		}
		if got := r.recorder(t).Status.TunerAddress; got != before {
			t.Errorf("the address went from %s to %s, want the same pod", before, got)
		}
	})
}

// A Recorder's status changes only with its tuner's pod, never with a note.
func TestNotesWriteNothingToTheAPIServer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		wait(5 * second)
		before := r.api.count("")
		for note := range 12 {
			r.plays(vocal, sine(220+float64(note)*20, -20))
		}
		if got := r.api.count("") - before; got != 0 {
			t.Errorf("12 notes wrote %d times, want never", got)
		}
	})
}

func TestABrokenProgramHasNoEffectOnASession(t *testing.T) {
	t.Parallel()
	refuses := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	cases := []struct {
		name  string
		plays http.HandlerFunc
	}{
		{"a tuner that floods", says(vocalAt(220), 0)},
		{"a tuner that sends something else", says("<!DOCTYPE html>\n", 0)},
		{"a line that never ends", says("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 0)},
		{"a tuner that hangs", saysOnce(vocalAt(220))},
		{"a tuner that never answers", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
		{"a tuner that refuses", refuses},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, darkAfter("0s"))
				r.tuner().says(c.plays)
				wait(second)
				for _, step := range []struct {
					act   func()
					state string
				}{
					{r.tap, stateStarting},
					{func() {
						r.recorders.change(func() {
							r.recorders.levels, r.recorders.current = testLevels, stateLine(map[string]any{"capturing": true})
						})
					}, stateRecording},
				} {
					step.act()
					wait(5 * time.Millisecond)
					r.expectPicture(t, step.state)
					wait(second)
				}
				for seconds := range 12 {
					r.saves(float64(seconds) / 2)
				}
				if got := r.picture(t); got.Message != "" || got.Tracks[0].Peak == nil || *got.Tracks[0].Peak != -12.5 {
					t.Errorf("the line is %s, want a recording with its levels", r.line(t))
				}
				r.tap()
				wait(second)
				r.expectRecordings(t, 1, 0)
				r.expectPicture(t, stateReady)
			})
		})
	}
}

// After an edit of the Studio, the old pod runs for a moment longer. The channel 11
// is somebody else's then.
func TestThePitchesOfOtherChannelsAreNotShown(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{
		"another Source":          strings.Replace(vocalAt(220), sourceName, "other", 1),
		"another name":            strings.Replace(vocalAt(220), "vocal", "trumpet", 1),
		"another number":          strings.Replace(vocalAt(220), ":11,", ":12,", 1),
		"no channel in the state": `{"source":"` + sourceName + `","state":"listening"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, darkAfter("5s"))
				r.tuner().says(says(line, 50*time.Millisecond))
				wait(6 * second)
				r.expectPitches(t)
				r.expectTuner(t, tunerStarting)
				r.expectDark(t)
			})
		})
	}
}

// The room of the names: the vocal's microphone hears the drum's layer from the
// loudspeakers, louder than the overheads beside it. Only the pitches tell the two
// apart, and they come from the tuner's pod.
func TestTheNameOfANewLayerFromTheTunersPitches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		vocal float64
		want  []string
	}{
		{"the notes of the first layer", 220, []string{"overhead-left", "overhead-right"}},
		{"notes of its own", 311, []string{"overhead-left", "overhead-right", "vocal"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				audio := newFakeAudio(t)
				r := newLayeredRoom(t, func(w *world) {
					w.api.put(recordersKind, practice(layering, tuning))
					w.audio = audio
				})
				r.key("enter")
				audio.plays(1, sine(220, -20))
				r.takeOf(t, "space", 6*second, "kick")
				audio.plays(1, nil)
				audio.plays(vocal, sine(c.vocal, -20))
				r.goOn(second)
				r.key("space")
				r.until(t, "a take", isTaking)
				r.loud["vocal"], r.loud["overhead-left"], r.loud["overhead-right"] = -20, -30, -30
				r.goOn(6 * second)
				clear(r.loud)
				r.goOn(second)
				r.key("space")
				r.goOn(second)
				takes := r.songs(t)[0].Spec.Takes
				if got := takes[len(takes)-1].Inputs; len(takes) != 2 || !slices.Equal(got, c.want) {
					t.Errorf("the %d takes end with the inputs %q, want %q", len(takes), got, c.want)
				}
			})
		})
	}
}
