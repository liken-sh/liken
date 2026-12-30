package main

// What a musician notices: which instrument plays which, and which one
// goes quiet.

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

func TestADeclaredConnectionPlays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected, keysPort, synthPort)
		status := w.connection(t, "keys-to-synth").Status
		if status.From != keysPort || status.To != synthPort || status.Node != stage {
			t.Errorf("the status is %+v, want %s to %s on %s", status, keysPort, synthPort, stage)
		}
		var reasons []string
		for _, event := range w.api.recorded.About(connectionKind, "keys-to-synth") {
			reasons = append(reasons, event.Type+" "+event.Reason)
		}
		if len(reasons) == 0 || reasons[len(reasons)-1] != "Normal "+reasonPortsConnected {
			t.Errorf("the Events are %v, want the last to say that the ports are connected", reasons)
		}
	})
}

// A restart finds the connection in the kernel, and touches neither the
// router nor the cluster.
func TestARestartChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		stopMatcher, stopNode := w.startMatcher(t), w.startNode(t, stage, w.router)
		settle()
		w.expectConnected(t, keysToSynth)
		stopNode()
		stopMatcher()
		w.router.take()
		writes := w.api.writeCount()

		w.startNode(t, stage, w.router)
		w.startMatcher(t)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		w.expectConnected(t, keysToSynth)
		w.expectDone(t)
		if got := w.api.writeCount() - writes; got != 0 {
			t.Errorf("the restart wrote %d times to the cluster, want none", got)
		}
	})
}

func TestAnUnpluggedKeyboardGoesQuietAndComesBack(t *testing.T) {
	cases := []struct {
		name, location string
		card           int
		want           string
	}{
		{"in the same USB port", "3-9", 1, keysToSynth},
		{"in another USB port", "3-4", 3, "28:0 24:0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := playing(t)
				w.router.unplug(t, 1)
				settle()
				w.expectDone(t, "silence 24:0")
				w.expectCondition(t, "keys-to-synth", conditions.False, reasonNoMatch, "spec.from.selector", "source")

				w.router.plug(t, c.card, c.location, keyboard)
				settle()
				w.expectDone(t, "connect "+c.want)
				w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
			})
		})
	}
}

// The kernel's announcements are enough to end a held note, so it ends
// while the API server is away too.
func TestAnUnpluggedKeyboardGoesQuietWithoutTheAPIServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.api.server.SetDown(true)
		w.router.unplug(t, 1)
		settle()
		w.expectDone(t, "silence 24:0")
		w.api.server.SetDown(false)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.expectDone(t)
		w.expectCondition(t, "keys-to-synth", conditions.False, reasonNoMatch)
	})
}

// The last pod's report says what the keyboard fed.
func TestAKeyboardUnpluggedDuringARestartGoesQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		stop := w.startNode(t, stage, w.router)
		settle()
		stop()
		w.router.take()
		w.router.unplug(t, 1)
		w.startNode(t, stage, w.router)
		settle()
		w.expectDone(t, "silence 24:0")
	})
}

func TestASilenceThatFailsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.router.mu.Lock()
		w.router.broken = 1
		w.router.mu.Unlock()
		w.router.unplug(t, 1)
		time.Sleep(nodeRetry + time.Second)
		synctest.Wait()
		w.expectDone(t, "silence 24:0")
	})
}

func TestASecondKeyboardDoesNotStopTheMusic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.router.plug(t, 3, "3-4", keyboard)
		settle()
		w.expectConnected(t, keysToSynth)
		w.expectDone(t)
		w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected, "stage-usb-09e8-0049-3-4-port-1-source")
	})
}

// Every jack of an interface matches a selector that names only the
// interface. The jacks arrive one at a time, and none of them is chosen.
func TestASelectorThatMatchesEveryJackConnectsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("to-any", keysSelector, `device.attributes["midi.liken.sh"].vendor == "0763"`)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		w.router.plug(t, 3, "3-4", eightJacks)
		settle()
		w.expectConnected(t)
		w.expectCondition(t, "to-any", conditions.False, reasonSeveralMatches, "matches 8 destinations", "port-1-destination", "port-8-destination")
	})
}

// A selector can fail on one device. That must not stop a connection
// between two others when somebody plugs that device in.
func TestADeviceThatASelectorFailsOnDoesNotStopTheMusic(t *testing.T) {
	const selector = keysSelector + ` ||
(device.attributes["midi.liken.sh"].vendor != "1397" && device.attributes["midi.liken.sh"].serial.split("-")[1] == "7")`
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("keys-to-synth", selector, synthSelector)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		settle()
		w.router.take()
		w.router.plug(t, 3, "3-4", eightJacks)
		settle()
		w.expectConnected(t, keysToSynth)
		w.expectDone(t)
		w.declare("new", selector, synthSelector)
		settle()
		w.expectCondition(t, "new", conditions.False, reasonInvalidSelector, "spec.from.selector", "index out of bounds")
	})
}

func TestADeletedConnectionDisconnectsAndGoesQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.api.remove(connectionsPath, "keys-to-synth")
		settle()
		w.expectConnected(t)
		w.expectDone(t, "disconnect "+keysToSynth, "silence 24:0")
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status.Connections; len(got) != 0 {
			t.Errorf("the MidiPort still reports %+v", got)
		}
	})
}

// The keyboard still plays the synthesizer, although nobody wants that
// any more, and its MidiPort says so until the kernel lets go.
func TestAConnectionThatTheKernelKeepsIsReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.router.setStuck(true)
		w.api.remove(connectionsPath, "keys-to-synth")
		settle()
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status.Connections; len(got) != 1 || !got[0].Connected {
			t.Errorf("the MidiPort reports %+v, want the connection that the kernel still has", got)
		}
		w.router.setStuck(false)
		time.Sleep(nodeRetry + time.Second)
		synctest.Wait()
		w.expectDone(t, "disconnect "+keysToSynth, "silence 24:0")
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status.Connections; len(got) != 0 {
			t.Errorf("the MidiPort still reports %+v", got)
		}
	})
}

// Two objects for one pair are one connection, and it stays until both
// are gone.
func TestTwoObjectsForOnePairAreOneConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.declare("again", keysSelector, synthSelector)
		settle()
		w.expectDone(t)
		w.expectCondition(t, "again", conditions.True, reasonPortsConnected)
		w.api.remove(connectionsPath, "keys-to-synth")
		settle()
		w.expectDone(t)
		w.api.remove(connectionsPath, "again")
		settle()
		w.expectDone(t, "disconnect "+keysToSynth, "silence 24:0")
	})
}

func TestTheJacksOfAnInterfaceAreDistinct(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.plug(t, 3, "3-4", eightJacks)
		jack := `device.attributes["midi.liken.sh"].vendor == "0763" && device.attributes["midi.liken.sh"].port == `
		w.declare("first", keysSelector, jack+"1")
		w.declare("third", keysSelector, jack+"3")
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		settle()
		w.expectConnected(t, "20:0 28:0", "20:0 28:2")
		w.expectCondition(t, "third", conditions.True, reasonPortsConnected, "stage-usb-0763-2011-3-4-port-3-destination")
	})
}

// A pod that plays the synthesizer's raw MIDI keeps the router out. The
// connection is made when the pod is done, although nothing announces
// that.
func TestABusyOutputIsReportedAndTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		synth := sequencer.Address{Client: clientOf(2)}
		w.router.setBusy(synth, true)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		settle()
		w.expectCondition(t, "keys-to-synth", conditions.False, reasonConnectFailed, "in use", "resource temporarily unavailable")

		writes := w.api.writeCount()
		time.Sleep(10 * nodeRetry)
		synctest.Wait()
		if got := w.api.writeCount() - writes; got != 0 {
			t.Errorf("the operator wrote %d times while the port stayed busy, want none", got)
		}

		w.router.setBusy(synth, false)
		time.Sleep(nodeRetry + time.Second)
		synctest.Wait()
		w.expectConnected(t, keysToSynth)
		w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
	})
}

// The operator removes a connection of an instrument that nobody declared
// and no claim has, and leaves the ones of programs.
func TestAnUndeclaredConnectionGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		keys, synth := sequencer.Address{Client: clientOf(1)}, sequencer.Address{Client: clientOf(2)}
		w.router.addCables(t, 5, 4)
		program := sequencer.Address{Client: 129}
		w.router.join(keys, cableAt(5, 0))
		w.router.join(program, synth)
		w.router.join(synth, keys)
		settle()
		w.expectConnected(t, "129:0 24:0", keysToSynth)
		w.expectDone(t, "disconnect 20:0 36:0", "disconnect 24:0 20:0", "silence 36:0", "silence 20:0")
	})
}

// The pod on a machine makes no change before it has read every
// MidiConnection, because one that it hasn't read looks like one that
// nobody declared.
func TestNothingChangesBeforeTheClusterIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		stop := w.startNode(t, stage, w.router)
		settle()
		stop()
		w.router.take()

		w.api.forbid(connectionsPath, true)
		w.startNode(t, stage, w.router)
		time.Sleep(time.Minute)
		synctest.Wait()
		w.expectConnected(t, keysToSynth)
		w.api.forbid(connectionsPath, false)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.expectConnected(t, keysToSynth)
		w.expectDone(t)
	})
}

// A machine that stops reporting for a moment keeps its connection, and
// the condition says that nobody knows.
func TestAMachineThatIsNotReadyKeepsItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.setReady(stage, false)
		settle()
		w.expectConnected(t, keysToSynth)
		w.expectDone(t)
		w.expectCondition(t, "keys-to-synth", conditions.False, reasonNodeNotReady, stage)
		w.setReady(stage, true)
		settle()
		w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
	})
}

// The synthesizer is on another machine than the keyboard.
func TestInstrumentsOnTwoMachinesAreNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		other := newFakeRouter(t)
		w.setReady(booth, true)
		w.router.unplug(t, 2)
		other.plug(t, 1, "1-2", synthesizer)
		w.startNode(t, booth, other)
		settle()
		w.expectCondition(t, "keys-to-synth", conditions.False, reasonDifferentMachines, stage, booth)
		expectSame(t, "the other router's connections", other.connected(), nil)
	})
}

func TestAStatusWriteThatFailsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.refuseStatus = 3
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		time.Sleep(2 * matcherRetry)
		synctest.Wait()
		w.expectConnected(t, keysToSynth)
		w.expectCondition(t, "keys-to-synth", conditions.True, reasonPortsConnected)
	})
}
