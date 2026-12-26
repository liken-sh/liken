package main

import (
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/studio-operator/studio"
)

var midiPaths = []string{portsPath, connectionsPath, synthesizersPath}

func (w *world) expectAudioReady(t *testing.T) {
	t.Helper()
	held := w.api.studio(t, "practice-room").Status.Conditions
	expectCondition(t, held, conditionWiringValid, conditions.True, reasonNamesResolved)
	expectCondition(t, held, conditionReady, conditions.True, reasonSourcesReady)
}

// A MIDI kind that is slow to arrive, or that RBAC forbids, takes nothing
// from the audio. InstrumentsReady follows when the kind is there.
func TestTheAudioIsReadyWithoutTheMidiKinds(t *testing.T) {
	type obstacle struct {
		name       string
		put, clear func(a *fakeAPI, path string)
	}
	obstacles := []obstacle{
		{"slow",
			func(a *fakeAPI, path string) { a.change(func(a *fakeAPI) { a.slow[path] = 8 * time.Second }) },
			func(a *fakeAPI, path string) { a.change(func(a *fakeAPI) { a.slow[path] = 0 }) }},
		{"forbidden",
			func(a *fakeAPI, path string) { a.forbid(true, path) },
			func(a *fakeAPI, path string) { a.forbid(false, path) }},
	}
	for _, path := range midiPaths {
		for _, c := range obstacles {
			t.Run(c.name+" "+kinds[path][1], func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newMidiWorld(t)
					c.put(w.api, path)
					w.run(t)
					w.expectAudioReady(t)
					w.expectInstruments(t, conditions.Unknown, reasonMidiKindsUnread, kinds[path][1]+"s", "The audio isn't affected")

					c.clear(w.api, path)
					time.Sleep(2 * time.Minute)
					synctest.Wait()
					w.expectAudioReady(t)
					w.expectInstruments(t, conditions.True, reasonInstrumentsFound)
					if slices.ContainsFunc(w.api.recorded.About(studio.StudioKind, "practice-room"), func(e events.Event) bool { return e.Type == "Warning" }) {
						t.Error("the operator posted a Warning, want none")
					}
				})
			})
		}
	}
}

func TestAnAudioOnlyStudioNeverWaitsForTheMidiKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.api.forbid(true, midiPaths...)
		w.run(t)
		w.expectAudioReady(t)
		if held := w.api.studio(t, "practice-room").Status.Conditions; len(held) != 2 {
			t.Errorf("the conditions are %+v, want only WiringValid and Ready", held)
		}
	})
}

// The operator loses its access while it runs. A recorder claims the
// ports in the status, so the last ones stay, and the audio is still
// followed.
func TestTheLastPortsStayWhileTheMidiKindsAreForbidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		before := w.instrument(t).NotePorts()
		w.api.forbid(true, midiPaths...)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.expectAudioReady(t)
		w.expectInstruments(t, conditions.Unknown, reasonMidiKindsUnread, "MidiPorts, MidiConnections, Synthesizers")
		if after := w.instrument(t).NotePorts(); len(before) != 2 || !slices.EqualFunc(before, after, func(a, b studio.InstrumentPort) bool { return a.MidiPort == b.MidiPort }) {
			t.Errorf("the ports are %+v, want the ones from before, %+v", after, before)
		}

		w.api.remove(sourcesPath, "rack-usb")
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.False, reasonSourceNotFound)

		w.plugIn(synthIn, synthOut)
		w.api.forbid(false, midiPaths...)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.expectInstruments(t, conditions.False, reasonNoMatch, "synth: keys:")
	})
}

// The stores of a new process are empty. A session that starts before they
// fill needs the ports that the process before it found.
func TestARestartKeepsThePortsUntilTheMidiKindsAreRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		earlier := newMidiWorld(t)
		earlier.run(t)
		left := earlier.api.studio(t, "practice-room")

		w := newMidiWorld(t)
		w.api.remove(studio.StudiosPath, studioNamespace+"/practice-room")
		w.api.put(studio.StudiosPath, left)
		w.api.change(func(a *fakeAPI) { a.slow[portsPath] = 8 * time.Second })
		w.run(t)
		w.expectAudioReady(t)
		w.expectInstruments(t, conditions.Unknown, reasonMidiKindsUnread, "MidiPorts")
		if got := w.instrument(t); !reflect.DeepEqual(got, left.Status.Instruments[0]) {
			t.Errorf("the instrument is %+v, want the one from before the restart, %+v", got, left.Status.Instruments[0])
		}
	})
}

// The last ports belong to another list of instruments after an edit of
// the spec, so they don't stay.
func TestTheLastPortsGoWithTheSpecThatHadThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.run(t)
		w.api.forbid(true, midiPaths...)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		renamed := withSynth(practiceRoom())
		renamed.Spec.Instruments[0].Name = "rack-synth"
		w.api.put(studio.StudiosPath, renamed)
		w.waitForIdle()
		w.expectInstruments(t, conditions.Unknown, reasonMidiKindsUnread)
		got := w.instrument(t)
		if got.Name != "rack-synth" || got.Ports[0].Connected != nil {
			t.Errorf("the instrument is %+v, want rack-synth, and nothing about a connection that the operator can't read", got)
		}
	})
}
