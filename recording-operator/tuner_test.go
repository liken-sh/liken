package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/behringer"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// vocal is the channel of the practice room that no instrument has.
const vocal = 11

func (r *tunedRoom) expectTuner(t *testing.T, state string, words ...string) {
	t.Helper()
	got := r.picture(t).Tuner
	if got == nil || got.State != state {
		t.Fatalf("the line is %s, want a tuner that is %s", r.line(t), state)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
	if len(words) == 0 && got.Message != "" {
		t.Errorf("the message is %q, want none", got.Message)
	}
}

// pitches returns the tracks of the last line that have a pitch.
func (r *tunedRoom) pitches(t *testing.T) map[string]picturedPitch {
	t.Helper()
	found := map[string]picturedPitch{}
	for _, track := range r.picture(t).Tracks {
		if track.Pitch != nil {
			found[track.Name] = *track.Pitch
		}
	}
	return found
}

func (r *tunedRoom) expectPitches(t *testing.T, names ...string) {
	t.Helper()
	got := r.pitches(t)
	for _, name := range names {
		if _, found := got[name]; !found {
			t.Errorf("the line is %s, want a pitch of %s", r.line(t), name)
		}
	}
	if len(got) != len(names) {
		t.Errorf("the pitches are %+v, want only %q", got, names)
	}
}

// trumpetRoom is the room of the tuner's examples.
func trumpetRoom(w *world) {
	w.addEnded(lastSaved, "practice-room/2026-12-21-1740")
	w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
		s.Spec.Sources[0].Channels = []studio.Channel{{Number: 1, Name: "kick"}, {Number: 2, Name: "overhead-left"}, {Number: 3, Name: "overhead-right"}, {Number: 4, Name: "trumpet"}}
		s.Spec.Groups = nil
		for _, channel := range s.Spec.Sources[0].Channels {
			s.Status.Sources[0].Channels = append(s.Status.Sources[0].Channels, studio.ChannelStatus{Number: channel.Number, Name: channel.Name, Capture: studio.Capture{Signal: fmt.Sprintf("Ch%02d", channel.Number)}})
		}
	}))
	w.api.put(mixersKind, object{"metadata": object{"name": "rack"}, "spec": object{"behringer": object{"address": mixerAddress}}})
	w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "channels") })
}

// Each example is what a room shows. The ones of the tuner are apart from the
// others, because they need its sound.
func TestTheExamplesOfTheTuner(t *testing.T) {
	t.Parallel()
	levels := []float64{-61.2, -48, -47.5, -14.2}
	cases := []struct {
		file   string
		sound  func(*fakeAudio)
		change func(*world)
		act    func(*testing.T, *tunedRoom)
	}{
		{"ready-tuner-starting", func(f *fakeAudio) { f.silent = true }, nil, func(*testing.T, *tunedRoom) {}},
		{"ready-tuner-failed", func(f *fakeAudio) { f.server.SetDown(true) }, nil, func(*testing.T, *tunedRoom) {}},
		{"ready-tuner-pitch", nil, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["live"] = clone(recording.Live{Levels: true}) })
		}, func(t *testing.T, r *tunedRoom) {
			mixer := behringertest.New(t)
			r.mixers.Connect(mixerAddress+":10024", mixer)
			for mixer.Open() == 0 {
				wait(second)
			}
			r.plays(4, sine(462.84, -20))
			sent := map[int]float64{}
			for index, level := range levels {
				place, _ := behringer.MeterPlace(fmt.Sprintf("Ch%02d", index+1))
				sent[place] = level
			}
			mixer.SendLevels(sent)
		}},
		{"recording-tuner-pitch", nil, nil, func(t *testing.T, r *tunedRoom) {
			tunes(442)(r.world)
			r.startSession()
			r.plays(4, sine(525.92, -20))
			r.recorders.change(func() { r.recorders.levels = `{"peaks":[-61.2,-48,-47.5,-14.2],"rms":[-69.2,-56,-55.5,-22.2]}` })
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			want := readExample(t, c.file+".json")
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, c.sound, trumpetRoom, orNothing(c.change))
				c.act(t, r)
				wait(100 * time.Millisecond)
				if got := clone(like(r.picture(t), want)); !reflect.DeepEqual(got, clone(want)) {
					t.Errorf("the line is\n%s\nwant\n%v", r.line(t), clone(want))
				}
			})
		})
	}
}

func TestWhatTheTunerHears(t *testing.T) {
	t.Parallel()
	const left = 3
	inputs := func(names ...any) func(*world) {
		return func(w *world) {
			w.addSynth()
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["tuner"] = object{"inputs": names} })
		}
	}
	cases := []struct {
		name   string
		change func(*world)
		names  []string
	}{
		{"every channel of a session", nil, []string{"overhead-left", "vocal"}},
		{"the return of an instrument too", func(w *world) { w.addSynth() }, []string{"overhead-left", "vocal"}},
		{"a backing track too", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
				s.Spec.BackingTracks = []studio.BackingTrack{{Name: "phone", Channels: []string{"vocal"}}}
			}))
		}, []string{"overhead-left", "vocal"}},
		{"no channel that the Recorder leaves out", func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["channels"] = object{"exclude": []any{"vocal"}} })
		}, []string{"overhead-left"}},
		{"a channel in its inputs", inputs("vocal"), []string{"vocal"}},
		{"an instrument in its inputs", inputs("synth"), []string{"overhead-left"}},
		{"the rest beside a name that the Studio lacks", inputs("guitar", "vocal"), []string{"vocal"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, orNothing(c.change))
				r.audio.plays(left, sine(220, -12))
				r.plays(vocal, sine(329.63, -20))
				r.expectTuner(t, tunerListening)
				r.expectPitches(t, c.names...)
			})
		})
	}
}

func TestATunerWithoutAChannelSaysSo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		input string
		words []string
	}{
		"a name that the Studio lacks":   {"guitar", []string{"spec.tuner.inputs", "guitar"}},
		"an instrument without a return": {"synth", []string{"The tuner has nothing to hear", "synth"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, func(w *world) {
					w.addSynth(func(s *studio.Studio) { s.Spec.Instruments[0].Returns = nil })
					w.api.edit(recordersKind, practiceKey, func(o object) { o["spec"].(object)["tuner"] = object{"inputs": []any{c.input}} })
				})
				r.expectTuner(t, tunerFailed, c.words...)
				r.expectPicture(t, stateReady)
				if _, asked := r.audio.streams(); asked != 0 {
					t.Errorf("the tuner asked %d times for sound that it doesn't need", asked)
				}
			})
		})
	}
}

// A mistake in the Recorder says nothing about the instruments. The next
// press explains it.
func TestATunerWithAChannelThatIsntThere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.startSession()
		r.api.edit(recordersKind, practiceKey, func(o object) { o["spec"].(object)["channels"] = object{"include": []any{"cowbell"}} })
		wait(second / 4)
		r.expectTuner(t, tunerStarting)
		r.expectPicture(t, stateRecording)
	})
}

// audio-api itself waits up to 10 seconds for the machine of the interface.
func TestTheTunerWaitsForASlowAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, func(f *fakeAudio) { f.late = 9 * time.Second })
		wait(8 * second)
		r.expectTuner(t, tunerListening)
		if _, asked := r.audio.streams(); asked != 1 {
			t.Errorf("the tuner asked %d times, want once", asked)
		}
	})
}

// Without spec.tuner the pod has no access, and nobody expects that it
// listens.
func TestWithoutATunerNothingAsksForSound(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(220, -20))
		r.expectPitches(t, "vocal")
		r.api.edit(recordersKind, practiceKey, func(o object) { delete(o["spec"].(object), "tuner") })
		wait(second / 4)
		if open, _ := r.audio.streams(); open != 0 || strings.Contains(r.line(t), `"tuner"`) || len(r.pitches(t)) != 0 {
			t.Errorf("%d streams are open, and the line is %s, want nothing about a tuner", open, r.line(t))
		}
		_, before := r.audio.streams()
		wait(time.Minute)
		if _, asked := r.audio.streams(); asked != before {
			t.Errorf("control asked %d times for sound", asked-before)
		}
	})
}

// One stream lasts through sessions and through the time when the screen is
// dark. Each one leaves an Event on the Source.
func TestTheStreamStaysOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil, darkAfter("1m"))
		seen := []string{}
		note := func() {
			p := r.picture(t)
			seen = append(seen, p.State)
			if p.Tuner == nil || p.Tuner.State != tunerListening {
				t.Errorf("in the state %s the line is %s, want a tuner that listens", p.State, r.line(t))
			}
		}
		note()
		r.cluster.lingers[pressedKey+"-recorder"] = true
		r.tap()
		wait(second)
		note()
		r.saves(10)
		r.plays(vocal, sine(220, -20))
		note()
		r.expectPitches(t, "vocal")
		r.audio.plays(vocal, nil)
		r.recorders.sayText(stateLine(map[string]any{"reason": "SignalLost", "message": "No audio has arrived"}))
		wait(second)
		note()
		r.tap()
		wait(second)
		note()
		if want := []string{stateReady, stateStarting, stateRecording, stateInterrupted, stateStopping}; !slices.Equal(seen, want) {
			t.Errorf("the states were %q, want %q", seen, want)
		}
		r.api.server.SetDown(true)
		wait(2 * second)
		if p := r.picture(t); p.State != stateUnknown || p.Tuner != nil {
			t.Errorf("the line is %s, want unknown without a tuner", r.line(t))
		}
		if open, asked := r.audio.streams(); open != 1 || asked != 1 {
			t.Errorf("%d streams are open after %d requests, want the first one", open, asked)
		}
	})
}

func TestTheTunerConnectsAgainWithPatience(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(220, -20))
		r.audio.server.SetDown(true)
		synctest.Wait()
		r.expectTuner(t, tunerStarting)
		r.expectPitches(t)
		r.audio.server.SetDown(false)
		wait(2 * second)
		r.expectTuner(t, tunerListening)
		r.audio.plays(vocal, nil)
		r.audio.change(func(f *fakeAudio) { f.refuse, f.cut = http.StatusForbidden, true })
		wait(20 * time.Minute)
		r.expectTuner(t, tunerFailed, "recording-operator hasn't given it access")
		r.expectPicture(t, stateReady)
		if _, asked := r.audio.streams(); asked < 20 || asked > 30 {
			t.Errorf("%d requests in 20 minutes, want about one each minute", asked)
		}
		r.audio.write(t, audioTokenFile, "second")
		r.audio.change(func(f *fakeAudio) { f.refuse, f.cut = 0, false })
		wait(lastTunerWait + second)
		r.expectTuner(t, tunerListening)
		if got := r.audio.tokens; got[0] != "Bearer first" || got[len(got)-1] != "Bearer second" {
			t.Errorf("the tokens were %q, want the current one each time", got)
		}
		if want := "/v1/audio/sources/" + sourceName + "/audio.wav"; r.audio.paths[0] != want {
			t.Errorf("the request was for %s, want %s", r.audio.paths[0], want)
		}
	})
}

// Somebody plugged in another mixer and expects the tuner to hear it now.
func TestANewSourceIsHeardAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, func(f *fakeAudio) { f.refuse, f.told = http.StatusNotFound, problem{Detail: "no Source"} })
		wait(10 * time.Minute)
		r.expectTuner(t, tunerFailed, "can't hear the mixer", "Turn it on")
		r.audio.change(func(f *fakeAudio) { f.refuse = 0 })
		r.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Status.Sources[0].Source = "node-1-usb-other" }))
		wait(second / 2)
		r.expectTuner(t, tunerListening)
		if got := r.audio.paths[len(r.audio.paths)-1]; !strings.Contains(got, "node-1-usb-other") {
			t.Errorf("the last request was for %s, want the new Source", got)
		}
	})
}

// The page says already that the mixer is off, and the tuner has nothing to
// add. A sound that still arrives is no reason to stop.
func TestATunerWhileTheStudioIsntReady(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.api.put(studiosKind, practiceRoom(mixerOff))
		wait(second)
		r.expectTuner(t, tunerListening)
		r.audio.server.SetDown(true)
		wait(5 * second)
		r.expectTuner(t, tunerStarting)
		wait(10 * time.Minute)
		r.expectTuner(t, tunerFailed, "The tuner isn't working. ", "Turn the mixer on")
		if _, asked := r.audio.streams(); asked != 1 {
			t.Errorf("the tuner asked %d times for a mixer that is off, want only the first time", asked)
		}
		r.audio.server.SetDown(false)
		r.api.put(studiosKind, practiceRoom())
		wait(second / 2)
		r.expectTuner(t, tunerListening)
	})
}

// Somebody who turns the laptop on first sees why the tuner doesn't start.
func TestATunerThatStartsWithoutAReadyStudio(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(*studio.Studio)
		want   []string
	}{
		{"the mixer is off", mixerOff, []string{"The tuner isn't working. The audio interface of practice-room isn't available", "Turn the mixer on"}},
		{"another reason", func(s *studio.Studio) {
			s.Status.Conditions[0].Status, s.Status.Conditions[0].Reason, s.Status.Conditions[0].Message = "False", "SeveralMatches", "Two Sources match rack"
		}, []string{"The tuner isn't working. ", "SeveralMatches: Two Sources match rack"}},
		{"no condition yet", func(s *studio.Studio) { s.Status = studio.StudioStatus{} }, []string{"The tuner isn't working. ", "hasn't written its Ready condition yet"}},
		{"a channel that isn't there", func(s *studio.Studio) { s.Spec.Groups = nil }, []string{"The tuner isn't working. ", "drums"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, darkAfter("0s"), func(w *world) { w.api.put(studiosKind, practiceRoom(c.change)) })
				r.expectTuner(t, tunerStarting)
				wait(11 * second)
				r.expectTuner(t, tunerFailed, c.want...)
				r.api.put(studiosKind, practiceRoom())
				wait(second / 2)
				r.expectTuner(t, tunerListening)
			})
		})
	}
}

// The operator writes the role when the Source appears, and control can be
// faster.
func TestARefusalRightAfterTheMixerCameOn(t *testing.T) {
	t.Parallel()
	refused := func(f *fakeAudio) { f.refuse = http.StatusForbidden }
	mixerComesOn := func(t *testing.T) *tunedRoom {
		r := newTunedRoom(t, refused, func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) })
		r.api.put(studiosKind, practiceRoom())
		return r
	}
	t.Run("and then access", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := mixerComesOn(t)
			for range 13 {
				wait(second / 2)
				r.expectTuner(t, tunerStarting)
			}
			r.audio.change(func(f *fakeAudio) { f.refuse = 0 })
			wait(second)
			r.expectTuner(t, tunerListening)
			var waits []time.Duration
			for index, at := range r.audio.asked[1:] {
				waits = append(waits, at.Sub(r.audio.asked[index]))
			}
			if want := []time.Duration{second, 2 * second, 4 * second}; !slices.Equal(waits, want) {
				t.Errorf("the waits were %s, want %s", waits, want)
			}
		})
	})
	t.Run("and no access", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := mixerComesOn(t)
			wait(16 * second)
			r.expectTuner(t, tunerFailed, "recording-operator hasn't given it access")
		})
	})
	t.Run("another failure shows at once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newTunedRoom(t, func(f *fakeAudio) { f.refuse = http.StatusUnauthorized })
			r.expectTuner(t, tunerFailed, "doesn't accept the token")
		})
	})
}

func TestAnotherReferenceAppliesAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.plays(vocal, sine(440, -20))
		if got := r.pitches(t)["vocal"]; got != (picturedPitch{69, 0, 440}) {
			t.Errorf("the pitch is %+v, want A4", got)
		}
		tunes(415)(r.world)
		wait(100 * time.Millisecond)
		if got := r.pitches(t)["vocal"]; got != (picturedPitch{70, 1.3, 440}) || r.picture(t).Tuner.Reference != 415 {
			t.Errorf("the line is %s, want B flat for a reference of 415 Hz", r.line(t))
		}
		if _, asked := r.audio.streams(); asked != 1 {
			t.Errorf("the tuner asked %d times for the sound, want once", asked)
		}
	})
}

func TestWhatTheTunerDoesToADarkScreen(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*tunedRoom)
		lit  bool
	}{
		{"nothing", func(*tunedRoom) {}, false},
		{"a failure", func(r *tunedRoom) {
			r.audio.change(func(f *fakeAudio) { f.cut, f.refuse = true, http.StatusForbidden })
		}, false},
		{"a held note", func(r *tunedRoom) { r.audio.plays(vocal, wind(466.16, -20, steady)) }, true},
		{"noise", func(r *tunedRoom) { r.audio.plays(vocal, noise(-20, rand.New(rand.NewPCG(5, 26)))) }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, nil, darkAfter("10s"))
				wait(10 * second)
				r.expectDark(t)
				c.act(r)
				wait(2 * second)
				if got := r.picture(t).Dark; got == c.lit {
					t.Errorf("the line is %s, want a lit screen: %v", r.line(t), c.lit)
				}
			})
		})
	}
}

// Without inputs the tuner hears the phone too, and a held note of a song lights a dark screen as any
// other does. The names of the inputs can leave the phone out.
func TestASongOfThePhoneAndADarkScreen(t *testing.T) {
	t.Parallel()
	const phoneLeftInTheStudio = 17
	for name, c := range map[string]struct {
		inputs []any
		lit    bool
	}{
		"every channel":     {nil, true},
		"without the phone": {[]any{"vocal"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, func(a *fakeAudio) { a.width = 18 }, func(w *world) {
					w.addPhone()
					w.api.edit(recordersKind, practiceKey, func(o object) {
						delete(o["spec"].(object), "channels")
						if c.inputs != nil {
							o["spec"].(object)["tuner"].(object)["inputs"] = c.inputs
						}
					})
				}, darkAfter("10s"))
				wait(12 * second)
				r.expectDark(t)
				r.audio.plays(phoneLeftInTheStudio, sine(220, -20))
				wait(2 * second)
				if got := r.picture(t).Dark; got == c.lit {
					t.Errorf("the screen is dark: %v, want lit to be %v", got, c.lit)
				}
			})
		})
	}
}

// Somebody who practices long notes looks at the screen all the time.
func TestHeldNotesKeepTheScreenLit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil, darkAfter("4s"))
		r.audio.plays(vocal, sine(220, -20))
		wait(6 * second)
		r.expectLit(t, stateReady)
		r.audio.plays(vocal, nil)
		wait(3 * second)
		r.expectLit(t, stateReady)
		wait(2 * second)
		r.expectDark(t)
	})
}

// A session comes first. Whatever happens to the tuner, the page and the key
// do what they do without one, and as fast.
func TestABrokenTunerHasNoEffectOnASession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		sound func(*fakeAudio)
	}{
		{"a stream that floods", func(f *fakeAudio) {
			f.floods = true
		}},
		{"a stream that is silent", func(f *fakeAudio) { f.silent = true }},
		{"a stream that ends", func(f *fakeAudio) { f.cut = true }},
		{"something else than sound", func(f *fakeAudio) { f.garbled = true }},
		{"a refusal", func(f *fakeAudio) { f.refuse = http.StatusForbidden }},
		{"no answer", func(f *fakeAudio) { f.server.SetDown(true) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, c.sound, darkAfter("0s"))
				at := func(act func(), state string) {
					t.Helper()
					began := time.Now()
					act()
					for r.picture(t).State != state && time.Since(began) < second {
						wait(time.Millisecond)
					}
					r.expectPicture(t, state)
					if took := time.Since(began); took > 5*time.Millisecond {
						t.Errorf("the screen was %s after %s, want at once", state, took)
					}
				}
				r.audio.plays(vocal, sine(220, -20))
				at(r.tap, stateStarting)
				wait(second)
				r.audio.plays(vocal, nil)
				at(func() {
					r.recorders.change(func() {
						r.recorders.levels, r.recorders.current = testLevels, stateLine(map[string]any{"capturing": true})
					})
				}, stateRecording)
				// That is longer than the tuner waits for a silent stream.
				for seconds := range 12 {
					r.saves(float64(seconds) / 2)
				}
				got := r.picture(t)
				if got.State != stateRecording || got.Message != "" || got.Tracks[0].Peak == nil || *got.Tracks[0].Peak != -12.5 {
					t.Errorf("the line is %s, want a recording with its levels", r.line(t))
				}
				r.expectRecordings(t, 1, 1)
				r.tap()
				wait(second)
				r.expectRecordings(t, 1, 0)
				r.expectPicture(t, stateReady)
			})
		})
	}
}

// The pitch comes as often as the levels, at most.
func TestThePitchKeepsTheGapOfLines(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, nil)
		r.audio.change(func(f *fakeAudio) { f.floods = true })
		r.plays(vocal, wind(466.16, -20, vibrato(40)))
		count := func() int {
			r.mu.Lock()
			defer r.mu.Unlock()
			return len(r.lines)
		}
		before := count()
		wait(second)
		if got := count() - before; got < 15 || got > 21 {
			t.Errorf("a second of a vibrato gave %d lines, want about 20", got)
		}
	})
}

func TestWhatAFailedTunerSays(t *testing.T) {
	t.Parallel()
	const start = "The tuner can't hear the mixer, because "
	cases := []struct {
		name  string
		sound func(*testing.T, *fakeAudio)
		want  string
	}{
		{"no authority", func(t *testing.T, f *fakeAudio) { f.remove(t, audioAuthorityFile) }, "audio-api isn't there. Install audio-operator, or update it"},
		{"no token", func(t *testing.T, f *fakeAudio) { f.remove(t, audioTokenFile) }, "this pod has no token for audio-api"},
		{"a token that isn't accepted", refusesSound(http.StatusUnauthorized, "about:blank", ""), "audio-api doesn't accept the token of this pod"},
		{"no access yet", refusesSound(http.StatusForbidden, "about:blank", ""), "recording-operator hasn't given it access to the sound yet"},
		{"an interface that is away", refusesSound(http.StatusConflict, "https://liken.sh/problems/away", ""), "it is away. Turn it on and check its USB cable"},
		{"four other taps", refusesSound(http.StatusServiceUnavailable, "https://liken.sh/problems/capture-busy", ""), "too many programs listen on its machine already. Stop one, or raise CAPTURE_TAPS of audio-operator"},
		{"another refusal", refusesSound(http.StatusServiceUnavailable, "about:blank", "the node has no Ready capture pod"), "audio-api refused: the node has no Ready capture pod"},
		{"a refusal without a word", refusesSound(http.StatusBadGateway, "", ""), "audio-api refused: 502 Bad Gateway"},
		{"something else than sound", func(_ *testing.T, f *fakeAudio) { f.garbled = true }, "audio-api sent something that isn't its sound"},
		{"too few channels", func(_ *testing.T, f *fakeAudio) { f.width = 4 }, "it has 4 channels, and the Studio names the channel 11"},
		{"silence", func(_ *testing.T, f *fakeAudio) { f.silent = true }, "no sound arrives from it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, func(f *fakeAudio) { c.sound(t, f) })
				// A refusal shows only when it stays.
				wait(16 * second)
				if got := r.picture(t).Tuner; got.State != tunerFailed || got.Message != start+c.want {
					t.Errorf("the tuner is %+v, want the message %q", got, start+c.want)
				}
			})
		})
	}
	if got := reasonOf(errors.New("dial tcp: connection refused")); got != "audio-api doesn't answer" {
		t.Errorf("any other failure is %q", got)
	}
}

func refusesSound(status int, kind, detail string) func(*testing.T, *fakeAudio) {
	return func(_ *testing.T, f *fakeAudio) { f.refuse, f.told = status, problem{Type: kind, Detail: detail} }
}

func TestTheNameOfAPitch(t *testing.T) {
	t.Parallel()
	off := func(cents float64) float64 { return 440 * math.Pow(2, cents/1200) }
	cases := []struct {
		name             string
		hertz, reference float64
		before           int
		want             picturedPitch
	}{
		{"A4", 440, 440, 0, picturedPitch{69, 0, 440}},
		{"a little flat", off(-0.01), 440, 0, picturedPitch{69, 0, 440}},
		{"the low B of a bass", 30.87, 440, 0, picturedPitch{23, 0.1, 30.87}},
		{"another reference", 440, 442, 0, picturedPitch{69, -7.9, 440}},
		{"above the middle", off(51), 440, 0, picturedPitch{70, -49, 453.15}},
		{"above the middle, coming from A4", off(51), 440, 69, picturedPitch{69, 50, 453.15}},
		{"below the middle, coming from B flat", off(49), 440, 70, picturedPitch{70, -50, 452.63}},
		{"far above the middle, coming from A4", off(56), 440, 69, picturedPitch{70, -44, 454.47}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := pitchOf(c.hertz, c.reference, c.before)
			if got != c.want || math.Signbit(got.Cents) != (c.want.Cents < 0) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
