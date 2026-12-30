package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

var dump = sequencer.Address{Client: 130}

// openProgram adds a client of the router that is a program, with one port.
func (r *fakeRouter) openProgram(at sequencer.Address, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ports[at] = sequencer.Port{Address: at, ClientName: name, Name: name, ClientType: sequencer.UserClient, Card: sequencer.NoCard, Capabilities: toMachine}
	r.announce()
}

func (r *fakeRouter) closeProgram(at sequencer.Address) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.ports, at)
	for c := range r.connections {
		if c.From == at || c.To == at {
			delete(r.connections, c)
		}
	}
	r.announce()
}

// foreignEvents returns the Events about programs that read an object.
func (w *world) foreignEvents(kind, name string) []events.Event {
	return slices.DeleteFunc(w.api.recorded.About(kind, name), func(e events.Event) bool { return e.Reason != reasonForeignReader })
}

// People get one Event for each time that the program comes, and the program
// stays connected.
func TestAProgramThatReadsACableIsReportedOnce(t *testing.T) {
	cases := []struct {
		name, kind, object string
		cable              sequencer.Address
		harm               string
	}{
		{"the drums", sequencerKind, "drums", cableAt(7, 0), "these notes stop for everybody"},
		{"the clock", clockKind, "band", cableAt(7, 1), "the clock and the notes stop for everybody"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, _ := drumming(t)
				w.startEngine(t)
				w.router.take()
				expect := func(count int) {
					t.Helper()
					got := w.foreignEvents(c.kind, c.object)
					total := 0
					for _, each := range got {
						total += int(each.Count)
						if each.Type != events.TypeWarning || !strings.Contains(each.Message, `"aseqdump"`) || !strings.Contains(each.Message, "client 130") || !strings.Contains(each.Message, c.harm) {
							t.Errorf("the Event is %s %q, want a Warning that names the program and what can happen", each.Type, each.Message)
						}
					}
					if total != count {
						t.Errorf("the program was reported %d times, want %d", total, count)
					}
				}
				w.router.openProgram(dump, "aseqdump")
				settle()
				expect(0)
				w.router.join(c.cable, dump)
				settle()
				expect(1)
				for range 5 {
					w.router.announce()
					settle()
				}
				time.Sleep(10 * time.Minute)
				expect(1)
				w.expectDone(t)
				w.router.closeProgram(dump)
				settle()
				w.router.openProgram(dump, "aseqdump")
				w.router.join(c.cable, dump)
				settle()
				expect(2)
			})
		})
	}
}

// The recorders, the listener, the conductor, and the Sequencers that hear
// something all read a cable of a claim. An instrument is no program, and
// neither is this operator's own port.
func TestNoReaderOfOursIsForeign(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.router.addCables(t, 9, 4)
		w.api.put(sequencersIn, "drums", drums())
		bass := drums()
		bass.Metadata.Name, bass.Status.Port = "bass", sequencerPort(stage, "studio", "bass")
		w.api.put(sequencersIn, "bass", bass)
		w.api.put(connectionsPath, "band-to-synth", midiConnection{Metadata: metadata{Name: "band-to-synth"}, Status: midiConnectionStatus{From: bandPort, To: synthPort, Node: stage}})
		w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		w.mustPrepare(t, w.allocateFor(t, "bass", "clock="+bandSource, "out="+synthDevice, "kick="+drumsDevice()))
		w.mustPrepare(t, w.allocate("notes", "drums="+drumsDevice()))
		w.startEngine(t).play(4)
		// The clock goes to both programs and the synthesizer, and the drums to
		// the synthesizer, the bass, and the notes.
		if got := w.router.connected(); len(got) != 7 {
			t.Errorf("the connections are %q, want 7", got)
		}
		for kind, names := range map[string][]string{sequencerKind: {"drums", "bass"}, clockKind: {"band"}} {
			for _, name := range names {
				if got := w.foreignEvents(kind, name); len(got) != 0 {
					t.Errorf("the %s %s has the Events %+v, want none", kind, name, got)
				}
			}
		}
	})
}
