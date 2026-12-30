package main

// A room with a keyboard that has pads, from the listener to a Recording. A pad can end
// a session, so most of these tests are about a hit that must do nothing.

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const padChannel = 10

// padded is a Recorder whose pads have the usual keys.
func padded(r *recording.Recorder) {
	r.Spec.Pads = &recording.Pads{Port: "keys", Channel: padChannel}
}

// padsRoom is a room with a listener. It says again and again what somebody played, as
// a line that comes twice.
type padsRoom struct {
	*room
	started time.Time
	played  map[int][]heardNote
	// frozen is the time of a line that waits in the network, and zero otherwise.
	frozen      time.Time
	isUnplugged bool
}

func newPadsRoom(t *testing.T, changes ...func(*recording.Recorder)) *padsRoom {
	t.Helper()
	r := &padsRoom{started: time.Now().Add(-time.Hour), played: map[int][]heardNote{}}
	r.room = newRoom(t, func(w *world) {
		w.addSynth()
		w.recorders.keyboard = r.says
	}, func(w *world) {
		w.api.put(recordersKind, practice(append([]func(*recording.Recorder){padded}, changes...)...))
	})
	r.startListenerPod(t)
	wait(second)
	return r
}

func (r *padsRoom) now() float64 {
	if !r.frozen.IsZero() {
		return milliseconds(r.frozen.Sub(r.started))
	}
	return milliseconds(time.Since(r.started))
}

func (r *padsRoom) says() string {
	port := heardPortNotes{Name: "keys", Connected: !r.isUnplugged}
	for channel, notes := range r.played {
		port.Channels = append(port.Channels, heardChannel{Channel: channel, Notes: notes})
	}
	body, _ := json.Marshal(heardNotes{Now: r.now(), Ports: []heardPortNotes{port}})
	return string(body)
}

// strikes plays a note on a channel, and sends the line of it.
func (r *padsRoom) strikes(channel, number int) {
	r.recorders.change(func() {
		start := r.now()
		r.played[channel] = append(r.played[channel], heardNote{number: number, velocity: 90, start: start, end: &start})
	})
	wait(50 * time.Millisecond)
}

func (r *padsRoom) hits(number int) { r.strikes(padChannel, number) }

func TestAPadStartsAndEndsASession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t)
		r.expectRecordings(t, 0, 0)
		r.hits(40)
		wait(second)
		r.saves(12)
		r.expectRecordings(t, 1, 1)
		r.expectPicture(t, stateRecording)
		// The listener goes on to repeat the hit.
		wait(10 * second)
		r.expectRecordings(t, 1, 1)
		r.hits(40)
		wait(5 * second)
		r.expectRecordings(t, 1, 0)
		if got := r.picture(t); got.NoPads || got.Live || got.Instruments != nil {
			t.Errorf("the line is %s, want pads that work, and nothing live", r.line(t))
		}
	})
}

// The keys that the screen had before it began come from the recorder, which saves the
// pads like any note.
func TestTheHistoryHasNoPads(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t, func(p *recording.Recorder) { p.Spec.Live = &recording.Live{Notes: true} })
		r.hits(40)
		wait(second)
		r.saves(12)
		const history = `{"from":0,"tracks":[{"name":"kick","peaks":[-12.5,null],"means":[-30,null]}],"instruments":[` +
			`{"name":"synth","channels":[{"channel":1,"seconds":[[0,[[40,500]]]]},{"channel":10,"seconds":[[1,[[50,20],%s[44,30.5]]]%s]}]},` +
			`{"name":"another","channels":[{"channel":10,"seconds":[[1,[[40,30]]]]}]}],"gaps":[[1.5,0.25]]}`
		r.recorders.change(func() { r.recorders.history = fmt.Sprintf(history, "[40,30],", ",[3,[[40,12]]]") })
		wait(second)
		answer, err := r.screen.Get("http://screen/overview")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = answer.Body.Close() }()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"session":"` + r.picture(t).Session.Name + `","markers":[],` + fmt.Sprintf(history, "", "")[1:]
		if string(body) != want {
			t.Errorf("the history is\n%s\nwant\n%s", body, want)
		}
	})
}

func TestAHitThatMustNotStartASession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*padsRoom)
	}{
		{"it is late", func(r *padsRoom) {
			r.recorders.change(func() { r.recorders.silent = true })
			r.strikes(padChannel, 40)
			hit := time.Now()
			wait(1500 * time.Millisecond)
			r.recorders.change(func() { r.recorders.silent, r.frozen = false, hit })
			wait(50 * time.Millisecond)
			r.recorders.change(func() { r.frozen = time.Time{} })
		}},
		{"it is from before the connection", func(r *padsRoom) {
			r.recorders.setDown(true)
			wait(second / 10)
			r.strikes(padChannel, 40)
			r.recorders.setDown(false)
		}},
		{"it is a piano key", func(r *padsRoom) { r.strikes(1, 40) }},
		{"the pad has no key", func(r *padsRoom) { r.hits(44) }},
		{"the key does nothing on this page", func(r *padsRoom) { r.hits(43) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t)
				c.act(r)
				wait(5 * second)
				r.expectRecordings(t, 0, 0)
				r.hits(40)
				wait(second)
				r.expectRecordings(t, 1, 1)
			})
		})
	}
}

func TestThePageSaysWhenThePadsDontWork(t *testing.T) {
	t.Parallel()
	const patient = 6 * second
	cases := []struct {
		name string
		act  func(*padsRoom)
		back func(*padsRoom)
	}{
		{"the listener is gone", func(r *padsRoom) { r.recorders.setDown(true) }, func(r *padsRoom) { r.recorders.setDown(false) }},
		{"the listener is silent", func(r *padsRoom) { r.recorders.change(func() { r.recorders.silent = true }) }, func(r *padsRoom) { r.recorders.change(func() { r.recorders.silent = false }) }},
		{"the port has no device", func(r *padsRoom) { r.recorders.change(func() { r.isUnplugged = true }) }, func(r *padsRoom) { r.recorders.change(func() { r.isUnplugged = false }) }},
		{"the keyboard is off", func(r *padsRoom) { r.addSynth(without("keys")) }, func(r *padsRoom) { r.addSynth() }},
		{"two devices have the name", func(r *padsRoom) {
			r.addSynth(func(s *studio.Studio) {
				other := s.Status.Instruments[0].Ports[0]
				other.Selector = "other"
				s.Status.Instruments = append(s.Status.Instruments, studio.InstrumentStatus{Name: "organ", Ports: []studio.InstrumentPort{other}})
			})
		}, func(r *padsRoom) { r.addSynth() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t, func(p *recording.Recorder) { p.Spec.Screen.DarkAfter = "1m" })
				wait(30 * second)
				c.act(r)
				wait(patient)
				if got := r.picture(t); !got.NoPads || got.Dark || got.State != stateReady {
					t.Errorf("the line is %s, want a lit Ready without pads", r.line(t))
				}
				// A keyboard can be off for days, and the time went on.
				wait(30 * second)
				r.expectDark(t)
				c.back(r)
				if r.api.exists(deploymentsKind, listenerKey) {
					r.startListenerPod(t)
				}
				wait(patient)
				r.expectDark(t)
				c.act(r)
				wait(patient)
				r.expectDark(t)
				r.tap()
				wait(second / 10)
				if got := r.picture(t); !got.NoPads || got.Dark {
					t.Errorf("the line is %s, want a lit one that says that the pads don't work", r.line(t))
				}
				wait(second)
				r.expectRecordings(t, 1, 1)
				r.tap()
				c.back(r)
				if r.api.exists(deploymentsKind, listenerKey) {
					r.startListenerPod(t)
				}
				wait(patient)
				if got := r.picture(t); got.NoPads {
					t.Errorf("the line is %s, want pads that work again", r.line(t))
				}
			})
		})
	}
}

// Without spec.live, somebody who plays the piano doesn't light the screen today, and
// the pads change nothing about that.
func TestWhatLightsAScreenWithPads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name            string
		live            *recording.Live
		channel, number int
		lit             bool
		notes           int
	}{
		{"a pad", nil, padChannel, 37, false, 0},
		{"the pad for the space bar", nil, padChannel, 40, true, 0},
		{"a piano key", nil, 1, 60, false, 0},
		{"a pad beside notes", &recording.Live{Notes: true}, padChannel, 37, false, 0},
		{"a piano key beside notes", &recording.Live{Notes: true}, 1, 60, true, 1},
		{"a pad without a key beside notes", &recording.Live{Notes: true}, padChannel, 50, true, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t, func(p *recording.Recorder) { p.Spec.Screen.DarkAfter, p.Spec.Live = "1m", c.live })
				wait(2 * time.Minute)
				r.expectDark(t)
				r.mu.Lock()
				before := len(r.lines)
				r.mu.Unlock()
				r.strikes(c.channel, c.number)
				if got := r.picture(t); got.Dark == c.lit {
					t.Errorf("the screen is dark: %v, want lit to be %v", got.Dark, c.lit)
				}
				notes := 0
				r.mu.Lock()
				defer r.mu.Unlock()
				for _, line := range r.lines[before:] {
					notes += strings.Count(line, `"notes":[[`)
				}
				if (notes > 0) != (c.notes > 0) {
					t.Errorf("%d lines have a note, want some: %v", notes, c.notes > 0)
				}
			})
		})
	}
}

// The keyboard repeats the note of a pad that somebody holds, or somebody drums on it.
func TestARollOnThePadForTheSpaceBarIsOneHit(t *testing.T) {
	t.Parallel()
	for _, every := range []time.Duration{100 * time.Millisecond, 250 * time.Millisecond, 600 * time.Millisecond} {
		t.Run(every.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t)
				for range 4 * second / every {
					r.hits(40)
					wait(every - 50*time.Millisecond)
				}
				r.expectRecordings(t, 1, 1)
				wait(second)
				r.hits(40)
				wait(second)
				r.expectRecordings(t, 1, 0)
			})
		})
	}
}

// The page loses the listener for some seconds in the middle of such a roll. The hits after
// that belong to it too, so they don't end the session that its first one began.
func TestARollDoesntEndTheSessionAfterANewConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t)
		drum := func(seconds int) {
			for range seconds * 2 {
				r.hits(40)
				wait(450 * time.Millisecond)
			}
		}
		drum(3)
		r.saves(12)
		r.expectRecordings(t, 1, 1)
		r.recorders.setDown(true)
		drum(3)
		r.recorders.setDown(false)
		drum(5)
		r.expectRecordings(t, 1, 1)
		wait(second)
		r.hits(40)
		wait(second)
		r.expectRecordings(t, 1, 0)
	})
}

// Somebody waits until the page doesn't say any more that the pads don't work, and hits one.
func TestAPadWorksAsSoonAsThePageSaysSo(t *testing.T) {
	t.Parallel()
	for _, away := range []time.Duration{4 * second, 6 * second, 7300 * time.Millisecond} {
		t.Run(away.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t)
				r.recorders.setDown(true)
				wait(away)
				if !r.picture(t).NoPads {
					t.Fatalf("the line is %s, want one that says that the pads don't work", r.line(t))
				}
				r.recorders.setDown(false)
				wait(r.untilThePadsWork(t))
				r.hits(40)
				wait(second)
				r.expectRecordings(t, 1, 1)
			})
		})
	}
}

// untilThePadsWork waits until the page says nothing about the pads, for up to 10
// seconds. It returns how long somebody takes to see that.
func (r *padsRoom) untilThePadsWork(t *testing.T) time.Duration {
	t.Helper()
	for range 1000 {
		if !r.picture(t).NoPads {
			return 10 * time.Millisecond
		}
		wait(10 * time.Millisecond)
	}
	t.Fatal("the page still says that the pads don't work")
	return 0
}

// Nobody has to know about a connection that was away for a moment, or that the page
// just began.
func TestAShortReconnectSaysNothingAboutThePads(t *testing.T) {
	t.Parallel()
	for _, away := range []time.Duration{0, 200 * time.Millisecond, 600 * time.Millisecond, second, 1200 * time.Millisecond} {
		t.Run(away.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPadsRoom(t)
				if away > 0 {
					r.recorders.setDown(true)
					wait(away)
					r.recorders.setDown(false)
				}
				for passed := time.Duration(0); passed < 5*second; passed += 10 * time.Millisecond {
					if r.picture(t).NoPads {
						t.Fatalf("after %v, the line is %s, want nothing about the pads", passed, r.line(t))
					}
					wait(10 * time.Millisecond)
				}
			})
		})
	}
}

// The status of a Recorder with pads doesn't change by itself, also not with each hit.
func TestAHitWritesNothingToTheRecorder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t)
		before := r.version()
		for range 100 {
			r.hits(44)
			wait(second)
		}
		if after := r.version(); after != before {
			t.Errorf("the version went from %v to %v", before, after)
		}
	})
}

func (r *padsRoom) version() (version any) {
	r.api.change(func(a *fakeAPI) { version = meta(a.objects[recordersKind][practiceKey])["resourceVersion"] })
	return version
}

// Nothing of a Recorder without pads is another than before, also when somebody plays
// the notes of pads.
func TestARecorderWithoutPadsHasNoneOfIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t, func(p *recording.Recorder) { p.Spec.Pads, p.Spec.Live = nil, &recording.Live{Notes: true} })
		r.hits(40)
		if got := r.picture(t); len(got.Instruments) != 1 {
			t.Fatalf("the line is %s, want the synth", r.line(t))
		}
		found := false
		r.mu.Lock()
		for _, line := range r.lines {
			found = found || strings.Contains(line, `"notes":[[40,90,`)
			if strings.Contains(line, "pad") {
				t.Errorf("the line %s has something about pads", line)
			}
		}
		r.mu.Unlock()
		if !found {
			t.Error("no line has the note of the pad")
		}
		r.recorders.setDown(true)
		wait(10 * second)
		if r.picture(t).NoPads {
			t.Error("the page misses pads that nobody asked for")
		}
		r.expectRecordings(t, 0, 0)
		if _, found := conditions.Find(r.recorder(t).Status.Conditions, conditionPadsReady); found {
			t.Error("the Recorder has PadsReady")
		}
	})
}

func TestAnEditOfThePadsAppliesAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newPadsRoom(t)
		r.api.edit(recordersKind, practiceKey, func(p object) {
			p["spec"].(object)["pads"] = object{"port": "keys", "channel": 3, "keys": []any{object{"note": 48, "key": "space"}}}
		})
		wait(second)
		r.hits(40)
		r.strikes(3, 40)
		wait(second)
		r.expectRecordings(t, 0, 0)
		r.strikes(3, 48)
		wait(second)
		r.expectRecordings(t, 1, 1)
	})
}

// The operator's side: which ports the listener claims, and what PadsReady says.

func (w *world) requestsOfTheListener(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, claim := range w.listenerClaims(t) {
		for _, request := range claim.Spec.Devices.Requests {
			names = append(names, request.Name)
		}
	}
	return names
}

func expectPads(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionPadsReady, status, reason, words...)
}

// addPads gives the synthesizer a second keyboard. Its pads are on another machine
// when node isn't node-1.
func addPads(node string) func(*studio.Studio) {
	return func(s *studio.Studio) {
		s.Status.Instruments[0].Ports = append(s.Status.Instruments[0].Ports, studio.InstrumentPort{
			Name: "pads", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: "pads", MidiPort: node + "-pads", Node: node,
		})
	}
}

func TestTheListenerOfThePads(t *testing.T) {
	t.Parallel()
	onPads := func(r *recording.Recorder) { r.Spec.Pads = &recording.Pads{Port: "pads", Channel: padChannel} }
	withNotes := func(r *recording.Recorder) { showing(false, true)(r) }
	cases := []struct {
		name   string
		node   string
		change func(*recording.Recorder)
		want   []string
	}{
		{"the pads alone", "node-1", func(*recording.Recorder) {}, []string{"pads"}},
		{"with levels", "node-1", showing(true, false), []string{"pads"}},
		{"with notes", "node-1", withNotes, []string{"keys", "pads"}},
		{"with notes of another machine", "node-2", withNotes, []string{"pads"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addSynth(addPads(c.node))
				w.offerScreen(t, onPads, c.change)
				if got := w.requestsOfTheListener(t); !slices.Equal(got, c.want) {
					t.Errorf("the listener claims %q, want %q", got, c.want)
				}
				expectPads(t, w.recorder(t), conditions.False, reasonListenerStarting)
				w.startListenerPod(t)
				r := w.recorder(t)
				expectPads(t, r, conditions.True, reasonPadsReady, "pads")
				if r.Status.ListenerAddress == "" {
					t.Error("the listener has no address")
				}
				expectNothingPruned(t, clone(r))
				_, live := conditions.Find(r.Status.Conditions, conditionLiveReady)
				if want := r.Spec.Live != nil; live != want {
					t.Errorf("the Recorder has LiveReady: %v, want %v", live, want)
				}
				w.api.edit(recordersKind, practiceKey, func(r object) {
					delete(r["spec"].(object), "pads")
					delete(r["spec"].(object), "live")
				})
				w.wait(second)
				r = w.recorder(t)
				if _, found := conditions.Find(r.Status.Conditions, conditionPadsReady); found || r.Status.ListenerAddress != "" || len(w.listenerClaims(t)) != 0 {
					t.Errorf("the status is %+v, want nothing about pads and no listener", r.Status)
				}
			})
		})
	}
}

// The claim of the notes stays the same, so nobody misses a note when somebody adds
// the pads.
func TestThePadsChangeNothingForTheNotes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(addPads("node-1"))
		w.offerLive(t)
		before := w.listenerClaims(t)
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["pads"] = object{"port": "pads", "channel": 10}
		})
		w.wait(second)
		if after := w.listenerClaims(t); len(after) != 1 || after[0].UID != before[0].UID {
			t.Errorf("the listener has the claims %+v, want the one of before", after)
		}
	})
}

func TestPadsReady(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		studio func(*studio.Studio)
		pads   string
		reason string
		words  []string
	}{
		{"no such port", func(*studio.Studio) {}, "drums", reasonPortNotFound, []string{"drums", studioName}},
		{"a port of the instrument itself", func(*studio.Studio) {}, "out", reasonPortNotFound, []string{"out"}},
		{"the keyboard is off", without("keys"), "keys", reasonPortsMissing, []string{"keys"}},
		{"two devices with the name", func(s *studio.Studio) {
			addPads("node-1")(s)
			s.Status.Instruments = append(s.Status.Instruments, studio.InstrumentStatus{Name: "organ", Ports: []studio.InstrumentPort{
				{Name: "pads", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: "others", MidiPort: "node-1-others", Node: "node-1"},
			}})
		}, "pads", reasonPortAmbiguous, []string{"2", "pads"}},
		{"a Studio that nobody has looked at", func(s *studio.Studio) { s.Status.Conditions = nil }, "keys", reasonNoPorts, []string{"InstrumentsReady"}},
	}
	for _, c := range cases {
		for _, notes := range []bool{false, true} {
			t.Run(c.name+map[bool]string{true: ", with notes"}[notes], func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.addSynth(c.studio)
					w.offerScreen(t, showing(false, notes), func(r *recording.Recorder) { r.Spec.Pads = &recording.Pads{Port: c.pads, Channel: padChannel} })
					expectPads(t, w.recorder(t), conditions.False, c.reason, c.words...)
					if !notes && len(w.listenerClaims(t)) != 0 {
						t.Error("the listener has a claim, want none without the pads")
					}
				})
			})
		}
	}
}

func TestARefusedListenerOfThePadsIsExplained(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.api.overQuota[claimsKind] = true
		w.offerScreen(t, padded)
		expectPads(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { a.overQuota[claimsKind] = false })
		w.wait(firstRefusalDelay + second)
		expectPads(t, w.recorder(t), conditions.False, reasonListenerStarting)
	})
}
