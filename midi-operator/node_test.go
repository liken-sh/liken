package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

func TestADeviceIsPublishedAsItsPorts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.startNode(t, stage, w.router)
		got := stored[midiPort](t, w.api, portsPath, keysPort)
		want := midiPortStatus{
			Node: stage, Direction: source, Port: 1, PortName: "MPK mini 3 MIDI 1", DeviceName: "MPK mini 3",
			Vendor: "09e8", Product: "0049", Location: "3-9",
		}
		if !reflect.DeepEqual(got.Status, want) {
			t.Errorf("the status is %+v, want %+v", got.Status, want)
		}
		uid := stored[midiPort](t, w.api, nodesPath, stage).Metadata.UID
		if owners := got.Metadata.OwnerReferences; len(owners) != 1 || owners[0] != (ownerReference{APIVersion: "v1", Kind: "Node", Name: stage, UID: uid}) {
			t.Errorf("the owners are %+v, want the Node %s", owners, stage)
		}

		w.router.unplug(t, 1)
		settle()
		expectSame(t, "the MidiPorts", w.api.names(portsPath), []string{synthPort, "stage-usb-1397-00d4-0123-port-1-source"})
	})
}

// A direction that a device doesn't have gets no MidiPort, and neither
// does a program, a virtual cable, or a card that has no identity.
func TestOnlyTheJacksOfHardwareArePublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{api: startFakeAPI(t), router: newFakeRouter(t), report: func(line string) { t.Log(line) }}
		w.setReady(stage, true)
		r := w.router
		r.plug(t, 1, "3-9", usbInstrument{vendor: "09e8", product: "0049", name: "Keys", ports: 1, capabilities: fromMachine})

		pci := writeCard(t, r.sysfs, 2, "pci0000:00/0000:03:00.0", "pci", "snd_hdsp")
		writeValues(t, pci, map[string]string{"vendor": "0x10ee", "device": "0x3fc5"})
		r.addPorts(2, "Hammerfall DSP", 1, toMachine, sequencer.TypeHardware)

		r.addCables(t, 3, 4)
		writeCard(t, r.sysfs, 4, "fw0/fw0.0", "firewire", "snd-bebob")
		r.addPorts(4, "Old interface", 1, fromMachine|toMachine, sequencer.TypeHardware)

		program := sequencer.Address{Client: 128}
		r.ports[program] = sequencer.Port{Address: program, Name: "aplaymidi", ClientType: sequencer.UserClient, Card: sequencer.NoCard, Capabilities: fromMachine | toMachine}
		through := sequencer.Address{Client: 14}
		r.ports[through] = sequencer.Port{Address: through, Name: "Midi Through", ClientType: sequencer.KernelClient, Card: sequencer.NoCard, Capabilities: fromMachine | toMachine}

		w.startNode(t, stage, r)
		expectSame(t, "the MidiPorts", w.api.names(portsPath), []string{
			"stage-pci-10ee-3fc5-0000-03-00-0-port-1-destination", keysPort,
		})
		// The virtual cables are expected on every machine, so only the
		// other card is worth a log line.
		_, skipped, err := readInventory(t.Context(), r, stage, r.sysfs)
		if err != nil || len(skipped) != 1 || !strings.Contains(skipped[0], "firewire") {
			t.Errorf("the skipped cards are %q, %v, want the FireWire card alone", skipped, err)
		}
	})
}

// Some makers give every unit one serial number.
func TestTwoDevicesWithOneSerialHaveTwoNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.plug(t, 3, "3-4", synthesizer)
		w.startNode(t, stage, w.router)
		names := strings.Join(w.api.names(portsPath), " ")
		for _, want := range []string{synthPort, "stage-usb-1397-00d4-3-4-port-1-destination"} {
			if !strings.Contains(names, want) {
				t.Errorf("the MidiPorts are %s, want %s among them", names, want)
			}
		}
	})
}

// Somebody deleted a MidiPort whose device is still plugged in.
func TestADeletedMidiPortComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := playing(t)
		w.api.remove(portsPath, keysPort)
		settle()
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status; len(got.Connections) != 1 || !got.Connections[0].Connected {
			t.Errorf("the status is %+v, want the connection in it", got)
		}
		w.expectConnected(t, keysToSynth)
	})
}

// The last pod created the object and ended before it wrote the status.
func TestAMidiPortWithNoStatusGetsOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(portsPath, keysPort, map[string]any{"metadata": map[string]any{"name": keysPort}})
		w.startNode(t, stage, w.router)
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status.Node; got != stage {
			t.Errorf("the port is on %q, want %s", got, stage)
		}
	})
}

// The kubelet starts the container again when the router is lost.
func TestTheNodeEndsWhenTheRouterIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		lost := errors.New("no such device")
		w.router.failure = lost
		close(w.router.changes)
		watcher, err := dynamic.NewForConfig(w.api.server.Config())
		must(t, err)
		client := apiclient.New(apiservertest.Host, w.api.server.Client(), "")
		n, err := newNode(client, w.router, stage, w.router.sysfs, w.router.cdi(), func(string) {})
		must(t, err)
		if err := n.run(t.Context(), watcher); !errors.Is(err, lost) {
			t.Errorf("the node returned %v, want the router's error", err)
		}
	})
}

// The kernel numbers the ports of a card's second raw MIDI device from
// 32, and a person counts jacks.
func TestThePortsOfACardAreNumberedInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.plug(t, 3, "3-4", usbInstrument{vendor: "0582", product: "012a", name: "UM-ONE", ports: 2, capabilities: toMachine})
		w.router.mu.Lock()
		w.router.addPort(3, 32, "UM-ONE", "UM-ONE Control", toMachine, sequencer.TypeHardware)
		w.router.mu.Unlock()
		w.router.unplug(t, 1)
		w.router.unplug(t, 2)
		w.startNode(t, stage, w.router)
		expectSame(t, "the MidiPorts", w.api.names(portsPath), []string{
			"stage-usb-0582-012a-3-4-port-1-destination", "stage-usb-0582-012a-3-4-port-2-destination", "stage-usb-0582-012a-3-4-port-3-destination",
		})
	})
}
