package main

// The sound of a Sequencer in a song. The room records all of its inputs, so drums
// that play on a synthesizer are in the levels like somebody who plays.

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// withDrumsElsewhere is an open song in a room whose sound module plays drums, on a
// clock that this room doesn't stop.
func withDrumsElsewhere(t *testing.T) *evening {
	e := withSoundModule(withClock(t))
	e.f.clock.sequencers = nil
	e.f.clock.bySequencers = []string{"sound-left", "sound-right"}
	song := withChorus("guitar")
	e.f.songs = []recording.Song{song}
	e.p.openSong(e.f, song)
	e.step()
	e.saving()
	e.wait(20 * time.Second)
	e.loud["sound-left"], e.loud["sound-right"] = -12, -12
	e.wait(500 * time.Millisecond)
	return e
}

func (e *evening) nextLayer() string {
	rows := e.drawn().Rows
	return rows[len(rows)-1].Name
}

func TestALayerOverTheDrumsOfASequencer(t *testing.T) {
	t.Parallel()
	noise := func(e *evening) {
		e.wait(4 * time.Second)
		e.plays(100*time.Millisecond, "guitar")
		e.wait(4 * time.Second)
	}
	for name, c := range map[string]struct {
		plays func(e *evening)
		want  string
	}{
		"somebody plays the bass": {func(e *evening) { e.plays(8*time.Second, "bass") }, "bass"},
		"nothing else sounds":     {func(e *evening) { e.wait(8 * time.Second) }, "sound-module"},
		"somebody plays the same synthesizer, too": {func(e *evening) {
			e.f.clock.bySequencers = nil
			e.plays(8*time.Second, "bass")
		}, "bass + sound-module"},
		"a cable makes a noise": {noise, "sound-module"},
		"a cable makes a noise, and nobody knows who plays": {func(e *evening) {
			e.f.clock.bySequencers = nil
			noise(e)
		}, "sound-module"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withDrumsElsewhere(t)
			if got := e.nextLayer(); got != "new layer" {
				t.Errorf("only the drums play, and the next layer is named %q", got)
			}
			e.key("space")
			e.until(0)
			c.plays(e)
			e.key("space")
			e.wait(time.Second)
			if layers := e.song().Spec.Layers; layers[len(layers)-1].Name != c.want {
				t.Errorf("the layer is %q, want %q", layers[len(layers)-1].Name, c.want)
			}
		})
	}
}

// A take over the other layers ends 4 seconds after them, when nobody plays.
func TestDrumsAfterTheEndOfTheSong(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bySequencers []string
		goesOn       bool
	}{
		"nobody plays":               {[]string{"sound-left", "sound-right"}, false},
		"perhaps it's not the drums": {nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := withDrumsElsewhere(t)
			e.key("space")
			e.until(0)
			e.plays(47*time.Second, "bass")
			e.f.clock.bySequencers = c.bySequencers
			e.wait(15 * time.Second)
			if e.p.busy() != c.goesOn {
				t.Errorf("15 s after the end, the take goes on: %v, want %v", e.p.busy(), c.goesOn)
			}
		})
	}
}

// drumRoom is a room whose synthesizer plays the drums of another MidiClock, and has the
// keyboard keys. The clock runs, the room has live notes, and nobody plays, so the drums
// are certain.
type drumRoom struct {
	*layeredRoom
	began time.Time
	// keys is what the listener says about the keyboard.
	keys heardPortNotes
}

func newDrumRoom(t *testing.T, changes ...func(*world)) *drumRoom {
	t.Helper()
	r := &drumRoom{began: time.Now(), keys: heardPortNotes{Name: "keys", Connected: true}}
	r.layeredRoom = newLayeredRoom(t, append([]func(*world){func(w *world) {
		w.addSynth(withPhone)
		w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelectorOf(t, "desk")] = true })
		w.api.put(midiClocksKind, midiClockNamed("desk"))
		w.api.put(midiClocksKind, midiClockNamed("another", func(clock object) { clock["status"].(object)["running"] = true }))
		w.api.edit(recordersKind, practiceKey, func(o object) {
			o["spec"].(object)["clock"] = object{"name": "desk", "playback": "computer"}
			o["spec"].(object)["live"] = object{"notes": true}
		})
		drums := drumsObject("another")
		drums["spec"].(object)["plays"] = object{"synthesizer": "jv-2080", "channel": 10}
		w.api.put(sequencersKind, drums)
		w.recorders.keyboard = r.says
	}}, changes...)...)
	r.startListener(t)
	r.clockSays(`{"state":"stopped"}`)
	return r
}

// startListener does nothing in a room without live notes.
func (r *drumRoom) startListener(t *testing.T) {
	if r.api.exists(deploymentsKind, listenerKey) {
		r.startListenerPod(t)
	}
}

func (r *drumRoom) says() string {
	body, _ := json.Marshal(heardNotes{Now: milliseconds(time.Since(r.began)), Ports: []heardPortNotes{r.keys}})
	return string(body)
}

// opensSong opens a song with one layer.
func (r *drumRoom) opensSong(t *testing.T) {
	t.Helper()
	r.key("enter", "enter")
	r.takeOf(t, "space", 5*second, "kick")
}

func (r *drumRoom) nextLayer(t *testing.T) string {
	t.Helper()
	rows := r.picture(t).Page.Rows
	return rows[len(rows)-1].Name
}

func (r *drumRoom) holds(channel heardChannel) {
	r.recorders.change(func() { r.keys.Channels = []heardChannel{channel} })
}

// What isn't certain is a person who plays.
func TestWhenTheDrumsAreCertain(t *testing.T) {
	t.Parallel()
	inSpec := func(resource, key string, change func(spec object)) func(*world) {
		return func(w *world) { w.api.edit(resource, key, func(o object) { change(o["spec"].(object)) }) }
	}
	inStatus := func(resource, key string, change func(status object)) func(*world) {
		return func(w *world) { w.api.edit(resource, key, func(o object) { change(o["status"].(object)) }) }
	}
	unready := []any{object{"type": "Ready", "status": "False", "reason": "NodeNotReady"}}
	at := func(ago time.Duration, r *drumRoom) float64 { return milliseconds(time.Since(r.began) - ago) }
	const drums, person = "new layer", "synth"
	for _, c := range []struct {
		name   string
		change func(*world)
		act    func(*drumRoom)
		want   string
	}{
		{"nobody plays", nil, nil, drums},
		{"another MidiClock that stands", inStatus(midiClocksKind, "another", func(s object) { s["running"] = false }), nil, person},
		{"a MidiClock on a machine that is off", inStatus(midiClocksKind, "another", func(s object) { s["conditions"] = unready }), nil, person},
		{"the pod may not read the MidiClocks", func(w *world) { w.api.change(func(a *fakeAPI) { a.forbidden[midiClocksKind] = true }) }, nil, person},
		{"the clock of the room stands", inSpec(sequencersKind, drumsKey, func(s object) { s["clock"] = "desk" }), nil, person},
		{"a muted Sequencer", inSpec(sequencersKind, drumsKey, func(s object) { s["muted"] = true }), nil, person},
		{"a Sequencer that isn't ready", inStatus(sequencersKind, drumsKey, func(s object) { s["conditions"] = unready }), nil, person},
		{"a Sequencer with a selector", inSpec(sequencersKind, drumsKey, func(s object) { s["plays"] = object{"selector": "true", "channel": 10} }), nil, person},
		{"without live notes", inSpec(recordersKind, practiceKey, func(s object) { delete(s, "live") }), nil, person},
		{"a synthesizer without a keyboard, beside one with it", func(w *world) {
			w.api.edit(studiosKind, namespace+"/"+studioName, func(o object) {
				synth := o["status"].(object)["instruments"].([]any)[0].(object)
				piano := clone(synth)
				piano["name"], piano["synthesizer"], piano["returns"] = "piano", "", []any{object{"channel": "vocal", "source": "rack", "number": 11}}
				synth["ports"] = synth["ports"].([]any)[1:]
				o["status"].(object)["instruments"] = []any{synth, piano}
			})
		}, nil, person},
		{"a chord that somebody holds", nil, func(r *drumRoom) {
			r.holds(heardChannel{Channel: 1, Notes: []heardNote{{number: 60, velocity: 90, start: at(0, r)}}})
			r.goOn(20 * second)
		}, person},
		{"the pedal is down", nil, func(r *drumRoom) { r.holds(heardChannel{Channel: 1, Controllers: map[string]int{"64": 127}}) }, person},
		{"a key a moment ago", nil, func(r *drumRoom) {
			r.holds(heardChannel{Channel: 1, Notes: []heardNote{{number: 60, velocity: 90, start: at(0, r), end: new(at(0, r))}}})
		}, person},
		{"a key a while ago", nil, func(r *drumRoom) {
			r.holds(heardChannel{Channel: 1, Notes: []heardNote{{number: 60, velocity: 90, start: at(0, r), end: new(at(0, r))}}})
			r.goOn(11 * second)
		}, drums},
		{"the keyboard is off", nil, func(r *drumRoom) { r.recorders.change(func() { r.keys.Connected = false }) }, person},
		{"the listener is away", nil, func(r *drumRoom) { r.api.remove(podsKind, listenerKey+"-0") }, person},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var changes []func(*world)
				if c.change != nil {
					changes = append(changes, c.change)
				}
				r := newDrumRoom(t, changes...)
				r.opensSong(t)
				if c.act != nil {
					c.act(r)
				}
				r.goOn(second)
				r.loud["overhead-left"], r.loud["overhead-right"] = -12, -12
				r.goOn(second)
				if got := r.nextLayer(t); got != c.want {
					t.Errorf("the synthesizer sounds, and the next layer is named %q, want %q", got, c.want)
				}
			})
		})
	}
}

// The last cymbal of the room's own drums still sounds when somebody opens a song.
func TestTheDrumsOfTheClockAreNobodyUntilTheyFade(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newDrumRoom(t, func(w *world) {
			w.api.edit(sequencersKind, drumsKey, func(o object) { o["spec"].(object)["clock"] = "desk" })
		})
		r.startConductor(t)
		r.opensSong(t)
		// kubectl can start the clock while a song is open.
		r.clockSays(clockLineOf("running", "started-by-kubectl", 1))
		r.loud["overhead-left"], r.loud["overhead-right"] = -12, -12
		r.goOn(second)
		r.clockSays(`{"state":"stopped","run":"started-by-kubectl"}`)
		r.goOn(3 * second)
		if got := r.nextLayer(t); got != "new layer" {
			t.Errorf("the drums fade, and the next layer is named %q", got)
		}
		r.goOn(5 * second)
		if got := r.nextLayer(t); got != "synth" {
			t.Errorf("long after the drums, somebody plays, and the next layer is named %q", got)
		}
	})
}
