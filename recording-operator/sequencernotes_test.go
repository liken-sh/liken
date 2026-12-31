package main

// The notes of the Sequencers on the live view, with the real operator and the real
// control. The test is the listener of these notes.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const bandListenerKey = practiceKey + "-sequencer-listener"

// bandSequencer plays the synthesizer of withSynth on the clock of the room.
func bandSequencer(name string, channel int) object {
	each := drumsObject("desk")
	each["metadata"] = object{"name": name, "namespace": namespace}
	each["spec"].(object)["plays"] = object{"synthesizer": "jv-2080", "channel": channel}
	each["status"].(object)["node"] = "node-1"
	each["status"].(object)["port"] = "node-1-sequencer-music-" + name + "-5f3a91c2-source"
	return each
}

func (w *world) putSequencer(name string, channel int) {
	w.api.change(func(*fakeAPI) { w.cluster.ports[sequencerSelector(namespace, name)] = true })
	w.api.put(sequencersKind, bandSequencer(name, channel))
}

// newBandRoom has drums and a bass on a clock that can start, and a keyboard whose keys
// are up.
func newBandRoom(t *testing.T) *room {
	t.Helper()
	r := newClockRoom(t, func(w *world) {
		w.addSynth()
		w.putSequencer("drums", 10)
		w.putSequencer("bass", 2)
		w.recorders.notes = quietKeys
		w.api.edit(recordersKind, practiceKey, func(r object) { r["spec"].(object)["live"] = object{"notes": true} })
	})
	r.startListenerPod(t)
	r.bandPlays(5000, "", "")
	r.startSequencerListener(t)
	return r
}

func (w *world) startSequencerListener(t *testing.T) {
	t.Helper()
	if !w.api.exists(deploymentsKind, bandListenerKey) {
		t.Errorf("nothing listens to the Sequencers: there is no Deployment %s", bandListenerKey)
		return
	}
	w.startPod(t, bandListenerKey, recorderContainer)
	w.wait(second)
}

// bandPlays has the listener of the Sequencers send a line.
func (r *room) bandPlays(now int, drums, bass string) {
	port := func(name string, channel int, notes string) string {
		return fmt.Sprintf(`{"name":%q,"connected":true,"channels":[{"channel":%d,"notes":[%s],"controllers":{},"bend":0.0,"program":null}]}`, name, channel, notes)
	}
	r.recorders.change(func() {
		r.recorders.band = fmt.Sprintf(`{"now":%d,"ports":[%s,%s]}`, now, port("bass", 2, bass), port("drums", 10, drums))
	})
	synctest.Wait()
}

// playing returns the notes of the Sequencers that sound in the last line. An ended note is
// in one line, which can be the last one for a second.
func (r *room) playing(t *testing.T) string {
	t.Helper()
	var all []string
	for _, each := range r.picture(t).Sequencers {
		words := []string{each.Name, fmt.Sprint("ch", each.Plays.Channel)}
		if each.Drums {
			words = append(words, "drums")
		}
		for _, note := range each.Plays.Notes {
			if note.end == nil {
				words = append(words, fmt.Sprint(note.number))
			}
		}
		all = append(all, strings.Join(words, " "))
	}
	return strings.Join(all, ", ")
}

func TestTheLiveViewHasTheNotesOfTheSequencers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		expect := func(when, want string) {
			t.Helper()
			wait(100 * time.Millisecond)
			if got := r.playing(t); got != want {
				t.Errorf("%s, the line has %q, want %q: %s", when, got, want, r.line(t))
			}
		}
		r.startsClock(t)
		expect("before the first note", "bass ch2, drums ch10 drums")
		r.bandPlays(9000, "[36,96,8990,null]", "")
		expect("while the bass rests", "bass ch2, drums ch10 drums 36")
		if got := r.picture(t).Instruments[0]; len(got.Channels) != 0 || !*got.Connected {
			t.Errorf("the keyboard has the notes %+v, want none of a Sequencer", got.Channels)
		}
		r.bandPlays(9100, "[36,96,8990,9030]", "[40,84,9090,null]")
		expect("with both", "bass ch2 40, drums ch10 drums")

		r.api.edit(sequencersKind, namespace+"/bass", func(s object) { s["spec"].(object)["muted"] = true })
		expect("with a muted bass", "bass ch2, drums ch10 drums")
		r.api.edit(sequencersKind, namespace+"/bass", func(s object) { s["spec"].(object)["muted"] = false })

		r.api.edit(studiosKind, namespace+"/"+studioName, func(s object) {
			s["status"].(object)["instruments"].([]any)[0].(object)["ports"] = []any{}
		})
		r.bandPlays(9300, "[38,96,9290,null]", "")
		expect("without the keyboard", "bass ch2, drums ch10 drums 38")
	})
}

// Then the names say what the clock says, and not that everybody rests.
func TestNobodyKnowsWhatASequencerPlaysWithoutItsListener(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		r.startsClock(t)
		r.bandPlays(9000, "[36,96,8990,null]", "")
		r.api.edit(podsKind, bandListenerKey+"-0", func(p object) { p["status"] = object{"phase": "Pending"} })
		wait(second)
		if got := r.playing(t); got != "" {
			t.Errorf("without the listener, the line has %q of the Sequencers", got)
		}
		if got := r.picture(t); len(got.Page.Rows) != 2 || got.Instruments[0].Connected == nil {
			t.Errorf("the page lost more than these notes: %s", r.line(t))
		}
	})
}

// A key that moves lights the screen, and keeps a clock going that somebody forgot. A
// program that plays does neither.
func TestTheNotesOfASequencerAreNobodysKeys(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		wait(11 * time.Minute)
		r.bandPlays(700000, "[36,96,699990,null]", "")
		wait(second)
		if got := r.picture(t); !got.Dark || r.playing(t) != "bass ch2, drums ch10 drums 36" {
			t.Errorf("the notes of the drums lit the screen, or didn't come: %s", r.line(t))
		}
		r.recorders.change(func() { r.recorders.notes = keysLine(700000, "[60,96,699990,null]") })
		wait(second)
		if r.picture(t).Dark {
			t.Error("a key of the keyboard didn't light the screen")
		}
	})
}

// The pads are on the listener of the keyboards, and somebody plays with them.
func TestASequencerThatComesOrGoesLeavesThePadsAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		before := stored[deployment](t, r.api, deploymentsKind, listenerKey)
		listens := func() []string {
			held := stored[recording.Recorder](t, r.api, recordersKind, practiceKey).Status.SequencerListener
			if held == nil {
				return nil
			}
			return held.Sequencers
		}
		if got := listens(); !slices.Equal(got, []string{"bass", "drums"}) {
			t.Errorf("the second listener has the ports of %q, want bass and drums", got)
		}
		r.putSequencer("click", 10)
		wait(second)
		r.startSequencerListener(t)
		if got := listens(); !slices.Equal(got, []string{"bass", "click", "drums"}) {
			t.Errorf("the second listener has the ports of %q, want the click too", got)
		}
		r.api.remove(sequencersKind, namespace+"/click")
		wait(second)
		after := stored[deployment](t, r.api, deploymentsKind, listenerKey)
		if before.ResourceVersion != after.ResourceVersion {
			t.Errorf("the listener with the pads was replaced: %+v", after.Spec.Template)
		}
	})
}

// The program sends a line for each message. The screen gets a few in each second, with
// every note.
func TestTheNotesOfASequencerWaitForTheNextLine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		wait(second)
		r.mu.Lock()
		before := len(r.lines)
		r.mu.Unlock()
		for n := range 20 {
			at := 700000 + 10*n
			r.bandPlays(at, fmt.Sprintf("[42,70,%d,%d]", at-5, at), "")
			wait(10 * time.Millisecond)
		}
		wait(lineGap)
		r.mu.Lock()
		defer r.mu.Unlock()
		lines := r.lines[before:]
		if most := int(200*time.Millisecond/lineGap) + 2; len(lines) > most {
			t.Errorf("%d lines for 20 notes in 200 ms, want at most %d", len(lines), most)
		}
		if got := strings.Count(strings.Join(lines, ""), "[42,70,"); got != 20 {
			t.Errorf("the lines have %d notes, want each of the 20 once: %q", got, lines)
		}
	})
}

// The band sends a line every few milliseconds. The picture is drawn for the ones that can go
// out, and what somebody does still shows at once.
func TestControlDrawsOnlyWhatAPersonCanSee(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for name, c := range map[string]struct {
		c     *control
		waits bool
	}{
		"right after a line":   {&control{publishedAt: now.Add(-lineGap / 2)}, true},
		"when a line can go":   {&control{publishedAt: now.Add(-lineGap)}, false},
		"on a dark screen":     {&control{publishedAt: now.Add(-lineGap / 2), isDark: true}, false},
		"before the first one": {&control{}, false},
	} {
		if got := c.c.waitsForLine(now); got != c.waits || got != (c.c.due != nil) {
			t.Errorf("%s, the notes wait: %v, and something draws them later: %v, want %v for both", name, got, c.c.due != nil, c.waits)
		}
	}
}

func TestAKeyShowsAtOnceWhileTheBandPlays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newBandRoom(t)
		r.startsClock(t)
		lit := func() (row int) {
			return slices.IndexFunc(r.picture(t).Page.Rows, func(row picturedRow) bool { return row.Lit })
		}
		before := lit()
		for n := range 12 {
			at := 700000 + 7*n
			r.bandPlays(at, fmt.Sprintf("[42,70,%d,%d]", at-5, at), "")
			key := []string{"down", "up"}[n%2]
			r.types(key)
			if got, want := lit(), before+1-n%2; got != want {
				t.Fatalf("right after %s, the row %d is lit, want %d", key, got, want)
			}
			wait(7 * time.Millisecond)
		}
	})
}
