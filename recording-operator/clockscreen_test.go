package main

// The clock of the room with the real control and the real operator. The test is
// midi-operator and the conductor: it answers a start with a status and with the
// lines of a clock.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	drumsKey = namespace + "/drums"
)

func clockKeysKey() string { return namespace + "/" + clockAccessName(new(practice())) }

func withRoomClock(r *recording.Recorder) {
	r.Spec.Clock = &recording.Clock{Name: "desk", Playback: "computer"}
}

func drumsObject(clock string) object {
	return object{
		"metadata": object{"name": "drums", "namespace": namespace},
		"spec":     object{"clock": clock, "plays": object{"synthesizer": "sound-module", "channel": 10}, "pattern": "straight-eighths"},
		"status": object{
			"patterns": []any{
				object{"name": "straight-eighths", "style": "rock", "beats": 4, "unit": 4},
				object{"name": "medium-swing", "style": "jazz", "beats": 4, "unit": 4},
			},
			"conditions": []any{object{"type": "Ready", "status": "True", "reason": "CablesConnected"}},
		},
	}
}

// newClockRoom has a clock that can start, and drums that follow it.
func newClockRoom(t *testing.T, changes ...func(*world)) *room {
	t.Helper()
	r := newRoom(t, append([]func(*world){func(w *world) {
		w.api.put(recordersKind, practice(withRoomClock, func(p *recording.Recorder) { p.Spec.Screen.DarkAfter = "10m" }))
		w.api.put(sequencersKind, drumsObject("desk"))
	}}, changes...)...)
	r.readyClock(t)
	return r
}

// readyClock lets the conductor of the Recorder wait for a start.
func (r *room) readyClock(t *testing.T) {
	t.Helper()
	r.clockSays(`{"state":"stopped"}`)
	// The Studio may have instruments already.
	held := stored[studio.Studio](t, r.api, studiosKind, namespace+"/"+studioName)
	if len(held.Spec.BackingTracks) == 0 {
		withPhone(&held)
		r.addPhone(func(s *studio.Studio) { *s = held })
	}
	r.api.change(func(*fakeAPI) { r.cluster.ports[clockSelectorOf(t, "desk")] = true })
	r.api.put(midiClocksKind, midiClockNamed("desk"))
	wait(second)
	r.startConductor(t)
	wait(2 * second)
}

func (r *room) edited(change func(status object)) {
	r.api.edit(recordersKind, practiceKey, func(o object) {
		if o["status"] == nil {
			o["status"] = object{}
		}
		change(o["status"].(object))
	})
	synctest.Wait()
}

func (r *room) clockSays(line string) {
	r.recorders.change(func() { r.recorders.clock = line })
	synctest.Wait()
}

// clock returns what the Recorder has.
func (r *room) clock(t *testing.T) recording.Clock { return *r.world.recorder(t).Spec.Clock }

func (r *room) drums(t *testing.T) sequencer {
	return stored[sequencer](t, r.api, sequencersKind, drumsKey)
}

func (r *room) types(names ...string) {
	for _, name := range names {
		k := keyNamed(name)
		if k.shift {
			_, _ = r.fakeKeyboard.keys.Write(keyRecord(keyEvent, leftShift, keyPressed))
		}
		r.hit(k.code)
		if k.shift {
			_, _ = r.fakeKeyboard.keys.Write(keyRecord(keyEvent, leftShift, keyReleased))
		}
		synctest.Wait()
	}
}

// startsClock presses J and lets the conductor begin the first bar.
func (r *room) startsClock(t *testing.T) string {
	t.Helper()
	r.types("j")
	wait(100 * time.Millisecond)
	run := r.clock(t).StartAt
	r.clockSays(clockLineOf("running", run, 0))
	return run
}

func clockLineOf(state, run string, bar int) string {
	return fmt.Sprintf(`{"state":%q,"run":%q,"beatsPerMinute":120,"beats":4,"unit":4,"bar":{"number":%d,"position":1,"nanoseconds":2}}`, state, run, bar)
}

func TestTheKeysWriteTheClockAndTheSequencer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		run := r.startsClock(t)
		if at, err := time.Parse(time.RFC3339, run); err != nil || time.Since(at) > second {
			t.Fatalf("J wrote the start %q", run)
		}
		r.types("=", "=", "=")
		if got := r.picture(t).Page.Clock; got.Tempo != "103 bpm · 4/4" || got.Place != "count-in" || got.Beat != 1 {
			t.Errorf("right after the keys the page has %+v", got)
		}
		if got := r.clock(t).BeatsPerMinute; got != 0 {
			t.Errorf("the tempo %v was written before the keys rested", got)
		}
		wait(second)
		if got := r.clock(t).BeatsPerMinute; got != 103 {
			t.Errorf("the Recorder has the tempo %v", got)
		}
		r.types("]", "1")
		wait(second)
		if got := r.drums(t).Spec; got.Pattern != "medium-swing" || !got.Muted {
			t.Errorf("the Sequencer has %+v", got)
		}
		r.types("j")
		wait(second)
		if got := r.clock(t); got.StartAt != "" || got.StopImmediately {
			t.Errorf("after the second J the Recorder has %+v", got)
		}
		if got := slices.Compact(slices.Sorted(slices.Values(r.api.patchedBy))); !slices.Equal(got, []string{partsFieldManager}) {
			t.Errorf("the field managers are %q", got)
		}
		// Two for J, one for the tempo, and one for each key of the drums.
		if got := []int{r.api.count("patch recorders"), r.api.count("patch sequencers")}; !slices.Equal(got, []int{3, 2}) {
			t.Errorf("the keys sent %v patches", got)
		}
		r.expectRecordings(t, 0, 0)
	})
}

func TestTheBeatGoesOnBetweenTheLines(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		run := r.startsClock(t)
		r.clockSays(clockLineOf("running", run, 1))
		var beats []string
		for range 5 {
			wait(250 * time.Millisecond)
			beats = append(beats, clockWords(r.picture(t).Page.Clock))
			wait(250 * time.Millisecond)
		}
		r.clockSays(clockLineOf("running", run, 2))
		beats = append(beats, clockWords(r.picture(t).Page.Clock))
		// Without the next bar, the count ends and doesn't guess.
		if got, want := strings.Join(beats, ", "), "bar 1 1, bar 1 2, bar 1 3, bar 1 4, bar 1 4, bar 2 1"; got != want {
			t.Errorf("the page counted %s, want %s", got, want)
		}
		r.edited(func(status object) { status["clock"] = object{"running": true, "startAt": run} })
		r.recorders.change(func() { r.recorders.clock = "" })
		wait(second)
		if got := clockWords(r.picture(t).Page.Clock); got != "playing" {
			t.Errorf("without the conductor the page has %q", got)
		}
	})
}

func TestASlowAPIServerNeverHoldsUpTheKeysOfTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		r.startsClock(t)
		r.network.holdWrites(true)
		r.types("]", "=")
		wait(400 * time.Millisecond)
		page := r.picture(t).Page
		if page.Clock.Tempo != "101 bpm · 4/4" || page.Rows[0].Print[0] != "jazz · medium swing" {
			t.Errorf("the page doesn't show the keys at once: %s", r.line(t))
		}
		r.hit(spaceBar)
		wait(pressTimeout + second)
		r.network.holdWrites(false)
		wait(second)
		if got := r.picture(t); got.Message == "" {
			t.Errorf("the screen doesn't say that nothing was written: %s", r.line(t))
		}
		wait(10 * second)
		if page := r.picture(t).Page; page.Clock.Tempo != "100 bpm · 4/4" || page.Rows[0].Print[0] != "rock · straight eighths" {
			t.Errorf("the page still has what nobody wrote: %s", r.line(t))
		}
		if got := []any{r.clock(t).BeatsPerMinute, r.drums(t).Spec.Pattern}; got[0] != 0. || got[1] != "straight-eighths" {
			t.Errorf("a key was sent late: %v", got)
		}
	})
}

func TestTheClockKeepsTheScreenOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		run := r.startsClock(t)
		for bar := range 350 {
			r.clockSays(clockLineOf("running", run, bar+1))
			wait(2 * second)
		}
		if r.picture(t).Dark {
			t.Error("the screen went dark while the clock ran")
		}
		r.clockSays(`{"state":"stopped"}`)
		wait(11 * time.Minute)
		if !r.picture(t).Dark {
			t.Error("the screen didn't go dark after the clock stopped")
		}
	})
}

func TestARoomWithoutMIDIOperator(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t, func(w *world) {
			w.api.remove(sequencersKind, drumsKey)
			w.api.missing[sequencersKind] = true
		})
		before := len(r.logs)
		wait(3 * time.Minute)
		if got := r.logs[before:]; len(got) > 0 {
			t.Errorf("in 3 minutes the log got %q", got)
		}
		r.types("j")
		wait(100 * time.Millisecond)
		if got := r.picture(t).Message; !strings.HasPrefix(got, "The clock starts, but nothing plays on it. Install midi-operator") {
			t.Errorf("the screen says %q", got)
		}
		r.hit(spaceBar)
		wait(second)
		r.expectRecordings(t, 1, 1)
	})
}

// The access can come later than the pod, for example after an upgrade.
func TestTheRowsComeWithTheAccess(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.api.put(sequencersKind, drumsObject("desk")) })
		r.network.refuse(sequencersKind)
		r.api.put(recordersKind, practice(withRoomClock))
		r.readyClock(t)
		wait(time.Hour)
		said := slices.DeleteFunc(slices.Clone(r.logs), func(line string) bool { return !strings.Contains(line, "Sequencers") })
		if len(said) != 1 || !strings.Contains(said[0], "forbidden") {
			t.Errorf("in an hour the log got %q, want one line with the reason", said)
		}
		if rows := r.picture(t).Page.Rows; len(rows) > 0 {
			t.Errorf("without the access the page has %+v", rows)
		}
		r.types("j")
		wait(second)
		if got := r.picture(t).Message; got != "" {
			t.Errorf("nobody knows whether a Sequencer follows, and J says %q", got)
		}
		r.network.refuse("")
		wait(accessWithin + second)
		if rows := r.picture(t).Page.Rows; len(rows) != 1 {
			t.Errorf("with the access the page has %+v", rows)
		}
	})
}

// The Recorder has the order, and the Studio says where people hear the synthesizer.
func TestTheRowsHaveTheOrderOfTheRecorder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t, func(w *world) {
			w.addSynth()
			for name, channel := range map[string]int{"drums": 10, "bass": 2} {
				each := drumsObject("desk")
				each["metadata"] = object{"name": name, "namespace": namespace}
				each["spec"].(object)["plays"] = object{"synthesizer": "jv-2080", "channel": channel}
				w.api.put(sequencersKind, each)
			}
		})
		rows := func() string {
			var names []string
			for _, row := range r.picture(t).Page.Rows {
				names = append(names, fmt.Sprintf("%s %d %v", row.Name, row.Channel, row.PlaysInto))
			}
			return strings.Join(names, ", ")
		}
		wait(second)
		if got, want := rows(), "bass 2 [overhead-left overhead-right], drums 10 [overhead-left overhead-right]"; got != want {
			t.Errorf("without an order the rows are %s, want %s", got, want)
		}
		r.api.edit(recordersKind, practiceKey, func(o object) {
			o["spec"].(object)["clock"].(object)["sequencers"] = []any{"strings", "drums"}
		})
		wait(second)
		if got, want := rows(), "drums 10 [overhead-left overhead-right], bass 2 [overhead-left overhead-right]"; got != want {
			t.Errorf("with the order the rows are %s, want %s", got, want)
		}
	})
}

// Somebody mutes by the digits while the mixer's interface drops out of a recording.
func TestTheDigitsStayWhenTheMixerIsAwayDuringASession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(o object) {
				o["spec"].(object)["clock"] = object{"name": "desk", "playback": "computer"}
			})
			w.api.put(sequencersKind, drumsObject("desk"))
			bass := drumsObject("desk")
			bass["metadata"] = object{"name": "bass", "namespace": namespace}
			w.api.put(sequencersKind, bass)
		})
		r.readyClock(t)
		r.goOn(rowsSettle + 2*second)
		r.key("space")
		r.goOn(3 * second)
		r.api.edit(recordersKind, practiceKey, func(o object) {
			o["spec"].(object)["clock"].(object)["sequencers"] = []any{"drums"}
		})
		r.goOn(second)
		saved := r.picture(t)
		before := rowsShown(saved.Page)
		if saved.State != stateRecording {
			t.Fatalf("the space bar began no session: %+v", saved)
		}
		off := func(ready string) {
			r.api.edit(studiosKind, namespace+"/"+studioName, func(o object) {
				for _, each := range o["status"].(object)["conditions"].([]any) {
					if held := each.(object); held["type"] == studio.ConditionReady {
						held["status"], held["reason"] = ready, "SourceNotReady"
					}
				}
			})
			r.goOn(2 * second)
		}
		off("False")
		away := r.picture(t)
		off("True")
		for state, got := range map[string]string{"while it is away": rowsShown(away.Page), "after that": rowsShown(r.picture(t).Page)} {
			if got != before {
				t.Errorf("%s (%s), the rows are\n%s\nand were\n%s", state, away.State, got, before)
			}
		}
	})
}

// The operator gives the access a moment after somebody added spec.clock.
func TestTheRowsComeRightAfterTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) { w.api.put(sequencersKind, drumsObject("desk")) })
		r.network.refuse(sequencersKind)
		r.api.put(recordersKind, practice(withRoomClock))
		wait(second)
		r.network.refuse("")
		wait(accessSoon + second)
		if rows := r.picture(t).Page.Rows; len(rows) != 1 {
			t.Errorf("5 seconds after the clock came, the page has the rows %+v", rows)
		}
	})
}

func TestTheKeysCanChangeOnlyWhatFollowsTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		other := drumsObject("another")
		meta(other)["name"] = "elsewhere"
		w.api.put(sequencersKind, drumsObject("desk"))
		w.api.put(sequencersKind, other)
		w.offerScreen(t, withRoomClock)
		names := func() string {
			held := stored[role](t, w.api, rolesKind, clockKeysKey())
			body, _ := json.Marshal(held.Rules)
			return string(body)
		}
		rules := func(patched string) string {
			return `[{"verbs":["patch"],"apiGroups":["recording.liken.sh"],"resources":["recorders"],"resourceNames":["` + recorderName + `"]},` +
				`{"verbs":["list","watch"],"apiGroups":["midi.liken.sh"],"resources":["sequencers"]}` + patched + `]`
		}
		of := func(list string) string {
			return `,{"verbs":["patch"],"apiGroups":["midi.liken.sh"],"resources":["sequencers"],"resourceNames":[` + list + `]}`
		}
		if got, want := names(), rules(of(`"drums"`)); got != want {
			t.Errorf("the Role has\n%s\nand not\n%s", got, want)
		}
		w.api.edit(sequencersKind, namespace+"/elsewhere", func(o object) { o["spec"].(object)["clock"] = "desk" })
		wait(second)
		if got, want := names(), rules(of(`"drums","elsewhere"`)); got != want {
			t.Errorf("with a second one the Role has\n%s\nand not\n%s", got, want)
		}
		w.api.remove(sequencersKind, namespace+"/elsewhere")
		w.api.remove(sequencersKind, drumsKey)
		wait(second)
		if got, want := names(), rules(""); got != want {
			t.Errorf("without any the Role has\n%s\nand not\n%s", got, want)
		}
		binding := stored[roleBinding](t, w.api, roleBindingsKind, clockKeysKey())
		if binding.RoleRef.Name != clockAccessName(new(practice())) || len(binding.Subjects) != 1 || binding.Subjects[0].Name != screenName(new(practice())) {
			t.Errorf("the RoleBinding is %+v", binding)
		}
		w.api.edit(recordersKind, practiceKey, func(o object) { delete(o["spec"].(object), "clock") })
		wait(second)
		if w.api.exists(rolesKind, clockKeysKey()) || w.api.exists(roleBindingsKind, clockKeysKey()) {
			t.Error("the access is still there without a clock")
		}
	})
}

// An update of the operator without its other manifests changes nothing about a
// session.
func TestARefusedAccessToTheClockIsNoLoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.protected[rolesKind] = true
		w.api.put(sequencersKind, drumsObject("another"))
		w.offerScreen(t, withRoomClock)
		w.api.edit(sequencersKind, drumsKey, func(o object) { o["spec"].(object)["clock"] = "desk" })
		wait(time.Hour)
		if tries := w.api.refused; tries < 2 || tries > 20 {
			t.Errorf("the operator tried %d times in an hour", tries)
		}
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
	})
}

// serveClock repeats the line of the conductor, and ends the connection when there
// is none.
func (f *fakeRecorders) serveClock(w http.ResponseWriter, r *http.Request) {
	for {
		f.mu.Lock()
		line, changed := f.clock, f.changed
		f.mu.Unlock()
		if line == "" {
			panic(http.ErrAbortHandler)
		}
		_, _ = fmt.Fprintln(w, line)
		w.(http.Flusher).Flush()
		select {
		case <-changed:
		case <-time.After(10 * time.Second):
		case <-r.Context().Done():
			return
		}
	}
}

// With the inputs of a mixer, a digit is a key of the row beside it.
func TestTheClockInARoomWithLayers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(o object) {
				o["spec"].(object)["clock"] = object{"name": "desk", "playback": "computer"}
			})
			w.api.put(sequencersKind, drumsObject("desk"))
		})
		r.readyClock(t)
		r.goOn(second)
		rows := r.picture(t).Page.Rows
		last := rows[len(rows)-1]
		if last.Kind != rowSequencer || last.Name != "drums" {
			t.Fatalf("the last row is %+v", last)
		}
		r.startsClock(t)
		r.key(last.Cap)
		r.goOn(second)
		if !r.drums(t).Spec.Muted {
			t.Errorf("the key %s didn't mute the drums", last.Cap)
		}
		r.key("enter")
		r.goOn(second)
		r.key("enter")
		r.goOn(second)
		if got := r.clock(t); got.StartAt != "" || !got.StopImmediately {
			t.Errorf("after a song opened, the Recorder has %+v", got)
		}
	})
}

// Somebody who drums on the pad for J starts the clock once, and doesn't stop it.
func TestAPadStartsAndStopsTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t, withRoomClock)
		r.api.put(sequencersKind, drumsObject("desk"))
		r.readyClock(t)
		const padJ, padTap, padBracket = 43, 38, 39
		r.hits(padJ)
		wait(300 * time.Millisecond)
		run := r.clock(t).StartAt
		if run == "" {
			t.Fatal("the pad didn't start the clock")
		}
		r.clockSays(clockLineOf("running", run, 1))
		for range 5 {
			r.hits(padJ)
			wait(200 * time.Millisecond)
		}
		if got := r.clock(t).StartAt; got != run {
			t.Fatalf("a roll on the pad left the start %q, want %q", got, run)
		}
		r.hits(padBracket)
		for range 4 {
			r.hits(padTap)
			wait(450 * time.Millisecond)
		}
		wait(2 * second)
		if tempo, pattern := r.clock(t).BeatsPerMinute, r.drums(t).Spec.Pattern; tempo != 120 || pattern != "medium-swing" {
			t.Errorf("the pads left %v bpm and the pattern %s, want 120 and medium-swing", tempo, pattern)
		}
		r.hits(padJ)
		wait(second)
		if got := r.clock(t).StartAt; got != "" {
			t.Errorf("after the roll a hit left the start %q", got)
		}
	})
}

// The space bar while a patch of the clock hangs.
func TestTheSpaceBarWhileAKeyOfTheClockHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newClockRoom(t)
		r.startsClock(t)
		r.network.holdWrites(true)
		r.types("]", "=", "1")
		wait(400 * time.Millisecond)
		r.network.holdWrites(false)
		r.hit(spaceBar)
		wait(second)
		r.expectRecordings(t, 1, 1)
		if r.clock(t).StartAt == "" {
			t.Error("the space bar stopped the clock")
		}
	})
}
