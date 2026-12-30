package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/behringer"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	mixerAddress = "192.0.2.10"
	quietKeys    = `{"now":5000,"ports":[{"name":"keys","connected":true,"channels":[]}]}`
)

// liveRoom is a room with a synthesizer whose sound comes back on the
// overheads, and with a mixer that sends its levels.
type liveRoom struct {
	*room
	mixer *behringertest.Mixer
}

func newLiveRoom(t *testing.T, live recording.Live, dark string, changes ...func(*studio.Studio)) *liveRoom {
	t.Helper()
	wired := func(s *studio.Studio) {
		withSynth(s)
		for _, channel := range s.Spec.Sources[0].Channels {
			s.Status.Sources[0].Channels = append(s.Status.Sources[0].Channels, studio.ChannelStatus{
				Number: channel.Number, Name: channel.Name, Capture: studio.Capture{Signal: fmt.Sprintf("Ch%02d", channel.Number), Tap: "PreEQ"},
			})
		}
	}
	r := &liveRoom{mixer: behringertest.New(t)}
	r.room = newRoom(t, func(w *world) {
		w.addSynth(append([]func(*studio.Studio){wired}, changes...)...)
		w.api.put(mixersKind, object{"metadata": object{"name": "rack"}, "spec": object{"behringer": object{"address": mixerAddress}}})
		w.recorders.notes = quietKeys
	}, darkAfter(dark), func(w *world) {
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["live"] = clone(live) })
	})
	r.mixers.Connect(mixerAddress+":10024", r.mixer)
	if live.Notes {
		w := r.world
		w.startListenerPod(t)
	}
	if live.Levels {
		r.reach()
	}
	wait(second)
	return r
}

// reach waits until control asks the mixer for its levels. This mixer sends
// them only in sends, so control closes the connection after a silence, and
// tries again in at most a minute.
func (r *liveRoom) reach() {
	for r.mixer.Open() == 0 {
		wait(second)
	}
}

// sends has the mixer send one level of a channel each 50 ms for a while.
func (r *liveRoom) sends(signal string, level float64, d time.Duration) {
	r.reach()
	place, _ := behringer.MeterPlace(signal)
	for range d / (50 * time.Millisecond) {
		r.mixer.SendLevels(map[int]float64{place: level})
		wait(50 * time.Millisecond)
	}
}

// plays has the listener send a line.
func (r *liveRoom) plays(line string) {
	r.recorders.change(func() { r.recorders.notes = line })
	synctest.Wait()
}

func keysLine(now int, notes string) string {
	return fmt.Sprintf(`{"now":%d,"ports":[{"name":"keys","connected":true,"channels":[{"channel":1,"notes":[%s],"controllers":{"64":127},"bend":0.0,"program":null}]}]}`, now, notes)
}

func (r *liveRoom) all() []picture {
	r.mu.Lock()
	defer r.mu.Unlock()
	var list []picture
	for _, line := range r.lines {
		var p picture
		_ = json.Unmarshal([]byte(line), &p)
		list = append(list, p)
	}
	return list
}

func TestTheLiveScreenShowsTheMixerAndTheInstrument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Levels: true, Notes: true}, "0s")
		r.sends("Ch11", -18.04, 100*time.Millisecond)
		got := r.picture(t)
		if !got.Live || len(got.Tracks) != 4 || got.Tracks[3].Number != 11 || got.Tracks[3].Peak == nil || *got.Tracks[3].Peak != -18 || got.Tracks[3].RMS != nil {
			t.Errorf("the line is %s, want -18 dBFS for the vocal on channel 11", r.line(t))
		}
		yes := true
		hundred, ten, left, middle := 100, 110, -15, 0
		want := []picturedInstrument{{
			Name: "synth", Tracks: []string{"overhead-left", "overhead-right"}, PlayedFrom: []string{"keys"}, Connected: &yes, Selection: "Harbor Set",
			Parts: []picturedPart{
				{Number: 1, Channel: 1, Patch: "Warm Piano", Bank: "PR-A 3", Level: &hundred, Pan: &left},
				{Number: 10, Channel: 10, Patch: "Room Kit", Bank: "USER 1", Drums: true, Level: &ten, Pan: &middle},
			},
		}}
		if !reflect.DeepEqual(got.Instruments, want) {
			t.Errorf("the instruments are %+v, want %+v", got.Instruments, want)
		}
	})
}

func TestASynthesizerThatPlaysOnePatch(t *testing.T) {
	t.Parallel()
	var player synthesizer
	body := `{"metadata":{"name":"jv-2080"},"status":{"mode":"Patch","selection":{"group":"PR-C","number":47,"name":"Glass Bells","channel":2},"conditions":[{"type":"Reachable","status":"True"}]}}`
	if err := json.Unmarshal([]byte(body), &player); err != nil {
		t.Fatal(err)
	}
	if got := player.parts(); !slices.Equal(got, []recording.Part{{Number: 1, Channel: 2, Patch: "Glass Bells"}}) {
		t.Errorf("the parts for a session are %+v, want the patch on channel 2", got)
	}
	drawn := viewedInstrument{name: "synth", synthesizer: &player}.draw(nil)
	if drawn.Selection != "Glass Bells" || drawn.Bank != "PR-C 47" || drawn.Parts != nil {
		t.Errorf("the screen gets %+v, want the patch, its bank, and no parts", drawn)
	}
	if got := (sound{Number: 3, Name: "Glass Bells"}).bank(); got != "" {
		t.Errorf("the bank of an unknown group is %q, want none", got)
	}
}

// A note is on the screen's own clock, whatever the listener's clock says,
// and one that is over by the time of the line is there all the same.
func TestEveryNoteReachesTheScreen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Notes: true}, "0s")
		before := len(r.all())
		r.plays(keysLine(800000, "[60,96,799990,null]"))
		wait(5 * time.Millisecond)
		r.plays(keysLine(800005, "[60,96,799990,800004],[64,90,800001,800005]"))
		wait(time.Second / 2)
		seen := map[int]heardNote{}
		for _, p := range r.all()[before:] {
			for _, channel := range p.Instruments[0].Channels {
				for _, note := range channel.Notes {
					if held, known := seen[note.number]; known && (held.start != note.start || held.end != nil) {
						t.Errorf("the note %d is there again: %+v, after %+v", note.number, note, held)
					}
					seen[note.number] = note
					if note.start > p.Now || p.Now-note.start > 100 {
						t.Errorf("the note %d began at %v in a line of %v", note.number, note.start, p.Now)
					}
				}
			}
		}
		for number, length := range map[int]float64{60: 14, 64: 4} {
			held := seen[number]
			if held.end == nil || *held.end-held.start != length {
				t.Errorf("the note %d is %+v, want one of %v ms", number, held, length)
			}
		}
	})
}

// A note that isn't saved must not look like a part of the session.
func TestTheScreenKnowsWhichNotesAreSaved(t *testing.T) {
	t.Parallel()
	elsewhere := func(s *studio.Studio) { s.Status.Instruments[0].Ports[0].Node = "node-2" }
	silent := strings.Replace(notesSaved, `"capturing":true,"count"`, `"capturing":false,"reason":"PortMissing","message":"The port keys is gone","count"`, 1)
	cases := []struct {
		name    string
		studio  []func(*studio.Studio)
		says    string
		saving  bool
		because string
	}{
		{"the recorder has the keyboard", nil, notesSaved, true, reasonSavingNotes},
		{"the recorder has no port", []func(*studio.Studio){elsewhere, without("out")}, `{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":48128,"sampleRate":48000,"gaps":0,"gapFrames":0}`, false, reasonNoPorts},
		{"the recorder has only the output of the synthesizer", []func(*studio.Studio){elsewhere}, notesSaved, false, reasonPortsMissing},
		{"the recorder lost the port", nil, silent, false, "PortMissing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLiveRoom(t, recording.Live{Notes: true}, "0s", c.studio...)
				if got := r.picture(t).Instruments[0]; got.Saving || !strings.Contains(r.line(t), `"saving":false`) {
					t.Errorf("before the session, the line is %s, want saving to be false", r.line(t))
				}
				r.startSession()
				r.recorders.sayText(c.says)
				wait(second)
				r.plays(keysLine(8000, "[60,96,7990,null]"))
				wait(100 * time.Millisecond)
				got := r.picture(t)
				if got.State != stateRecording || len(got.Instruments[0].Channels) != 1 || got.Instruments[0].Saving != c.saving {
					t.Errorf("the line is %s, want a recording with a note and saving to be %v", r.line(t), c.saving)
				}
				held, _ := conditions.Find(stored[recording.Recording](t, r.api, recordingsKind, namespace+"/"+got.Session.Name).Status.Conditions, conditionNotesCaptured)
				if held.Reason != c.because {
					t.Errorf("NotesCaptured has the reason %s, want %s", held.Reason, c.because)
				}
				r.recorders.setDown(true)
				synctest.Wait()
				if r.picture(t).Instruments[0].Saving {
					t.Errorf("without the recorder, the line is %s, want saving to be false", r.line(t))
				}
			})
		})
	}
}

// The Studio can get another keyboard while a session lasts.
func TestAKeyboardThatTheSessionDoesntKnowIsntSaved(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Notes: true}, "0s")
		r.startSession()
		r.recorders.sayText(notesSaved)
		wait(second)
		r.api.edit(studiosKind, namespace+"/"+studioName, func(s object) {
			s["status"].(object)["instruments"].([]any)[0].(object)["ports"].([]any)[0].(object)["selector"] = "another"
		})
		wait(second)
		if r.picture(t).Instruments[0].Saving {
			t.Errorf("the line is %s, want saving to be false", r.line(t))
		}
	})
}

// A key that is down when the listener dies would sound forever.
func TestAHeldNoteEndsWithTheListener(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Notes: true}, "0s")
		r.plays(keysLine(800000, "[60,96,799990,null]"))
		wait(time.Second)
		if got := r.picture(t).Instruments[0]; len(got.Channels) != 1 || len(got.Channels[0].Notes) != 1 || got.Channels[0].Notes[0].end != nil {
			t.Fatalf("the instrument is %+v, want a note that is held", got)
		}
		r.recorders.setDown(true)
		wait(2 * time.Second)
		if got := r.picture(t).Instruments[0]; len(got.Channels) != 0 || got.Connected != nil {
			t.Errorf("the instrument is %+v, want no note, and nothing about the keyboard", got)
		}
	})
}

// A state goes out at once, also right after a line, and levels come at
// most 20 times a second.
func TestAPressIsNeverLate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Levels: true, Notes: true}, "0s")
		r.reach()
		vocal, _ := behringer.MeterPlace("Ch11")
		first := len(r.all())
		for level := range 200 {
			r.mixer.SendLevels(map[int]float64{vocal: -60 + float64(level)/8})
			wait(5 * time.Millisecond)
		}
		if got := len(r.all()) - first; got < 15 || got > 21 {
			t.Errorf("one second of levels gave %d lines, want about 20", got)
		}
		wait(12 * time.Millisecond)
		pressed := time.Now()
		r.mixer.SendLevels(map[int]float64{vocal: -3})
		r.tap()
		synctest.Wait()
		for r.picture(t).State != stateStarting && time.Since(pressed) < time.Second {
			wait(time.Millisecond)
		}
		if took := time.Since(pressed); took > 5*time.Millisecond {
			t.Errorf("the screen showed the press after %s, want at once", took)
		}
	})
}

// The highest of several levels is the one that shows a clip.
func TestALineHasTheHighestPeakSinceTheLast(t *testing.T) {
	t.Parallel()
	var l loudness
	for _, peaks := range [][]float64{{-20, -30}, {-0.05, -40}, {-25, -35}} {
		l.add(measured(peaks, []float64{-10, -20}))
	}
	if !slices.Equal(l.peaks, []float64{-0.05, -30}) {
		t.Errorf("the peaks are %v, want the highest of each track", l.peaks)
	}
	if got, known := l.rms(1); !known || got != -20 {
		t.Errorf("the mean is %v, want -20", got)
	}
	l.shown = true
	if !slices.Equal(l.peaks, []float64{-0.05, -30}) {
		t.Error("the levels are gone before others came")
	}
	l.add(measured([]float64{-50, -60}, nil))
	if _, known := l.rms(0); !slices.Equal(l.peaks, []float64{-50, -60}) || known {
		t.Errorf("the next line has %+v, want only the new levels", l)
	}
}

// While a recorder measures, the mixer isn't asked, and afterwards it is
// again.
func TestTheRecorderTakesOverTheLevels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Levels: true}, "0s")
		if r.mixer.Open() != 1 {
			t.Fatalf("control has %d connections to the mixer, want one", r.mixer.Open())
		}
		r.startSession()
		wait(second)
		r.recorders.change(func() {
			r.recorders.levels = `{"at":1,"peaks":[-12.5,-31.2,-30.8,-144.5],"rms":[-20.5,-40,-41,-144.5]}`
			r.recorders.current = stateLine(map[string]any{"capturing": true, "outboxFreeBytes": int64(4 * 3 * 48000 * 3600)})
		})
		wait(2 * second)
		got := r.picture(t)
		if r.mixer.Open() != 0 || got.Tracks[0].RMS == nil || *got.Tracks[0].RMS != -20.5 {
			t.Errorf("control has %d connections to the mixer, and the line is %s", r.mixer.Open(), r.line(t))
		}
		if got.Session.FreeSeconds == nil || *got.Session.FreeSeconds != 3600 {
			t.Errorf("the free space is %v, want an hour", got.Session.FreeSeconds)
		}
		r.recorders.change(func() { r.recorders.levels = `{"peaks":[]}` })
		r.tap()
		wait(4 * second)
		if r.mixer.Open() != 1 {
			t.Errorf("control has %d connections to the mixer after the session, want one", r.mixer.Open())
		}
	})
}

func TestWhatLightsTheLiveScreen(t *testing.T) {
	t.Parallel()
	both := recording.Live{Levels: true, Notes: true}
	cases := []struct {
		name string
		live recording.Live
		act  func(*liveRoom)
		lit  bool
	}{
		{"nothing", both, func(r *liveRoom) { wait(second) }, false},
		{"a key", both, func(r *liveRoom) { r.plays(keysLine(900000, "[60,96,899990,null]")) }, true},
		{"a key without levels", recording.Live{Notes: true}, func(r *liveRoom) { r.plays(keysLine(900000, "[60,96,899990,900000]")) }, true},
		{"a key of long ago", both, func(r *liveRoom) { r.plays(keysLine(900000, "[60,96,1000,2000]")) }, false},
		{"a pedal", both, func(r *liveRoom) { r.plays(keysLine(900000, "")) }, false},
		{"sound of the instrument", both, func(r *liveRoom) { r.sends("Ch03", soundStarts+1, second) }, true},
		{"noise of the instrument", both, func(r *liveRoom) { r.sends("Ch03", soundStarts-1, second) }, false},
		{"a voice", both, func(r *liveRoom) { r.sends("Ch11", -6, second) }, false},
		{"the space bar", both, func(r *liveRoom) { r.tap() }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLiveRoom(t, c.live, "1m")
				wait(2 * time.Minute)
				r.expectDark(t)
				c.act(r)
				synctest.Wait()
				if got := r.picture(t); got.Dark == c.lit {
					t.Errorf("the screen is dark: %v, want lit to be %v", got.Dark, c.lit)
				}
			})
		})
	}
}

// Other sound keeps a lit screen on for as long as it lasts. A fade below
// soundStarts still counts until soundEnds.
func TestSoundKeepsALitScreenOn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		then float64
		dark bool
	}{{"it fades", soundEnds + 1, false}, {"it ends", soundEnds - 1, true}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newLiveRoom(t, recording.Live{Levels: true}, "4m")
				r.sends("Ch11", -20, time.Minute)
				r.sends("Ch11", c.then, 3*time.Minute+59*second)
				if r.picture(t).Dark {
					t.Fatal("the screen went dark before its time")
				}
				r.sends("Ch11", c.then, 2*second)
				if got := r.picture(t).Dark; got != c.dark {
					t.Errorf("the screen is dark: %v, want %v", got, c.dark)
				}
				wait(5 * time.Minute)
				r.expectDark(t)
			})
		})
	}
}

// A dark screen shows nothing, so its lines come once a second.
func TestADarkScreenGetsFewLines(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Levels: true}, "1m")
		wait(2 * time.Minute)
		r.reach()
		r.expectDark(t)
		before := len(r.all())
		for level := range 200 {
			r.sends("Ch11", -60-float64(level%5), 50*time.Millisecond)
		}
		if got := len(r.all()) - before; got > 11 {
			t.Errorf("ten dark seconds gave %d lines, want ten", got)
		}
	})
}

// The offset of two clocks is the smallest that was seen, because every
// line comes a little late.
func TestTheClockTrustsTheFastestLine(t *testing.T) {
	t.Parallel()
	var c remoteClock
	at := time.Now()
	for _, delay := range []time.Duration{40, 3, 90} {
		c.hear(time.Second, 5*time.Second+delay*time.Millisecond, at)
	}
	if got := c.local(2 * time.Second); got != 6*time.Second+3*time.Millisecond {
		t.Errorf("the local time is %s, want 6.003s", got)
	}
	// After a drift, the old offset counts for two windows at most.
	for range 3 {
		at = at.Add(clockWindow)
		c.hear(time.Second, 5*time.Second+20*time.Millisecond, at)
	}
	if got := c.local(2 * time.Second); got != 6*time.Second+20*time.Millisecond {
		t.Errorf("the local time is %s, want 6.02s", got)
	}
}

func TestTheOverviewHasTheSessionAndItsMarkers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		ask := func(want int) string {
			t.Helper()
			answer, err := r.screen.Get("http://screen/overview")
			if err != nil {
				t.Fatalf("GET /overview: %v", err)
			}
			defer func() { _ = answer.Body.Close() }()
			body, _ := io.ReadAll(answer.Body)
			if answer.StatusCode != want {
				t.Errorf("GET /overview answered %s, want %d", answer.Status, want)
			}
			return string(body)
		}
		ask(http.StatusNotFound)
		r.startSession()
		// A recorder of an earlier release.
		ask(http.StatusNotFound)
		history := strings.TrimSpace(readTestdata(t, "overview.json"))
		r.recorders.change(func() { r.recorders.history = history })
		r.api.edit(recordingsKind, pressedKey, func(o object) {
			o["spec"].(object)["markers"] = []any{object{"time": sessionStart.Add(12 * time.Second).Format(time.RFC3339), "label": "the slow one"}}
		})
		wait(second)
		if got := r.picture(t).Session.Markers; got != 1 {
			t.Errorf("the line counts %d markers, want 1", got)
		}
		var got, want map[string]any
		if err := json.Unmarshal([]byte(ask(http.StatusOK)), &got); err != nil {
			t.Fatalf("the overview isn't JSON: %v", err)
		}
		if err := json.Unmarshal([]byte(history), &want); err != nil {
			t.Fatal(err)
		}
		want["session"] = pressedName
		want["markers"] = []any{map[string]any{"seconds": 12.0, "label": "the slow one"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the overview is %v, want %v", got, want)
		}
		r.recorders.setDown(true)
		ask(http.StatusServiceUnavailable)
	})
}

// The Recorder decides what is watched and read. Without spec.live, the
// screen's account has no access to either kind.
func TestWithoutLiveNothingListens(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{}, "0s")
		got := r.picture(t)
		if got.Live || got.Instruments != nil || r.mixer.Dials() != 0 {
			t.Errorf("the line is %s, and the mixer has %d connections, want nothing live", r.line(t), r.mixer.Dials())
		}
	})
}

// From the watch of the Sequencers to the line for the screen.
func TestThePartOfDrumsOnAnotherClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLiveRoom(t, recording.Live{Notes: true}, "0s")
		r.api.edit(synthesizersKind, "jv-2080", func(o object) {
			var parts []any
			for number := 1; number <= 16; number++ {
				parts = append(parts, object{"number": number, "channel": number, "patch": object{"group": "PR-A", "number": number, "name": fmt.Sprint("Sound ", number)}, "level": 100, "pan": 0, "output": "Mix"})
			}
			o["status"].(object)["parts"] = parts
		})
		r.api.edit(recordersKind, practiceKey, func(o object) { o["spec"].(object)["clock"] = object{"name": "desk", "playback": "computer"} })
		other := drumsObject("another")
		other["spec"].(object)["plays"] = object{"synthesizer": "jv-2080", "channel": 10}
		r.api.put(sequencersKind, other)
		wait(5 * second)
		if got := shownParts(r.picture(t).Instruments[0]); got != "[10]" {
			t.Errorf("the drums on another clock play part 10, and the page has the parts %s", got)
		}
	})
}
