package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/cel"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/kubernetes/resourceslice"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	synthDevice = "usb-1397-00d4-0123-port-1-destination"
	keysDevice  = "usb-09e8-0049-3-9-port-1-source"

	synthOutDevice = "usb-1397-00d4-0123-port-1-source"
)

// claiming returns a world with a card of four cables, as card 5, and the
// operator on the machine.
func claiming(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.router.addCables(t, 5, 4)
	w.startNode(t, stage, w.router)
	w.router.take()
	return w
}

// allocate stores a claim that the scheduler gave devices to. Each of
// requests is <request>=<device>.
func (w *world) allocate(name string, requests ...string) *drav1.Claim {
	results := []map[string]string{{"request": "screen", "driver": "display.liken.sh", "pool": stage, "device": "card1-hdmi-a-1"}}
	for _, each := range requests {
		request, device, _ := strings.Cut(each, "=")
		results = append(results, map[string]string{"request": request, "driver": domain, "pool": stage, "device": device})
	}
	w.api.put(claimsPath, name, map[string]any{
		"metadata": map[string]any{"name": name, "namespace": "studio"},
		"status":   map[string]any{"allocation": map[string]any{"devices": map[string]any{"results": results}}},
	})
	return &drav1.Claim{Namespace: "studio", Name: name, Uid: w.uidOf(name)}
}

func (w *world) uidOf(claim string) string {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	return meta(w.api.objects[claimsPath][claim])["uid"].(string)
}

// prepare does what the kubelet and the container runtime do before a
// container starts. It returns the container's environment and its device
// nodes, or the error that the kubelet shows.
func (w *world) prepare(t *testing.T, claim *drav1.Claim) (environment, nodes []string, refused string) {
	t.Helper()
	response, err := w.driver.NodePrepareResources(t.Context(), &drav1.NodePrepareResourcesRequest{Claims: []*drav1.Claim{claim}})
	must(t, err)
	settle()
	answer := response.Claims[claim.Uid]
	if answer.Error != "" {
		return nil, nil, answer.Error
	}
	body, err := os.ReadFile(filepath.Join(w.router.cdi(), "midi.liken.sh-"+claim.Uid+".json"))
	must(t, err)
	var spec cdiSpec
	must(t, json.Unmarshal(body, &spec))
	edits := map[string]cdiEdits{}
	for _, device := range spec.Devices {
		edits[spec.Kind+"="+device.Name] = device.ContainerEdits
	}
	for _, device := range answer.Devices {
		for _, id := range device.CdiDeviceIds {
			environment = append(environment, edits[id].Env...)
			for _, node := range edits[id].DeviceNodes {
				nodes = append(nodes, node.Path)
			}
		}
	}
	slices.Sort(environment)
	slices.Sort(nodes)
	return environment, slices.Compact(nodes), ""
}

func (w *world) mustPrepare(t *testing.T, claim *drav1.Claim) (environment []string) {
	t.Helper()
	environment, _, refused := w.prepare(t, claim)
	if refused != "" {
		t.Fatalf("the claim %s was refused: %s", claim.Name, refused)
	}
	return environment
}

func (w *world) unprepare(t *testing.T, claim *drav1.Claim) {
	t.Helper()
	response, err := w.driver.NodeUnprepareResources(t.Context(), &drav1.NodeUnprepareResourcesRequest{Claims: []*drav1.Claim{claim}})
	must(t, err)
	if refused := response.Claims[claim.Uid].Error; refused != "" {
		t.Errorf("unpreparing the claim failed: %s", refused)
	}
	settle()
}

func (w *world) devices(t *testing.T) []resourceapi.Device {
	t.Helper()
	return stored[resourceslice.Slice[resourceapi.Device]](t, w.api, resourceslice.Path, "stage-midi.liken.sh").Spec.Devices
}

// offered returns the devices of the machine's ResourceSlice, each with
// the taints that it has.
func (w *world) offered(t *testing.T) []string {
	t.Helper()
	var devices []string
	for _, device := range w.devices(t) {
		line := device.Name
		for _, taint := range device.Taints {
			line += fmt.Sprintf(" %s:%s", taint.Key, taint.Effect)
		}
		devices = append(devices, line)
	}
	return devices
}

// A pod that claims both directions gets one cable, and nothing else of
// the machine's MIDI. When it ends, the synthesizer goes quiet once.
func TestAPodPlaysAndHearsWhatItClaimed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		claim := w.allocate("sequencer", "to-synth="+synthDevice, "keys="+keysDevice)
		environment, nodes, refused := w.prepare(t, claim)
		if refused != "" {
			t.Fatal(refused)
		}
		expectSame(t, "the environment", environment, []string{
			"MIDI_DEVICE_KEYS=/dev/snd/midiC5D0", "MIDI_DEVICE_KEYS_1=/dev/snd/midiC5D0",
			"MIDI_DEVICE_TO_SYNTH=/dev/snd/midiC5D0", "MIDI_DEVICE_TO_SYNTH_1=/dev/snd/midiC5D0",
		})
		expectSame(t, "the device nodes", nodes, []string{"/dev/snd/controlC5", "/dev/snd/midiC5D0"})
		w.expectConnected(t, "20:0 36:0", "36:0 24:0")
		w.expectDone(t, "connect 36:0 24:0", "connect 20:0 36:0")

		w.unprepare(t, claim)
		w.expectDone(t, "disconnect 36:0 24:0", "disconnect 20:0 36:0", "silence 24:0")
		w.unprepare(t, claim)
		w.expectDone(t)
		if left, _ := filepath.Glob(w.router.cdi() + "/*"); len(left) != 0 {
			t.Errorf("the CDI directory has %q, want nothing", left)
		}
	})
}

// A claim changes nothing for the keyboard that plays the same
// synthesizer, and two claims can have one port.
func TestAPortIsShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		w.declare("keys-to-synth", keysSelector, synthSelector)
		w.startMatcher(t)
		w.startNode(t, stage, w.router)
		first, second := w.allocate("first", "midi="+synthDevice), w.allocate("second", "midi="+synthDevice)
		w.mustPrepare(t, first)
		w.mustPrepare(t, second)
		w.expectConnected(t, keysToSynth, "36:0 24:0", "37:0 24:0")
		if got := stored[midiPort](t, w.api, portsPath, keysPort).Status.Connections; len(got) != 1 || got[0].Port != synthPort {
			t.Errorf("the keyboard's connections are %+v, want only the synthesizer", got)
		}
		w.unprepare(t, first)
		w.expectConnected(t, keysToSynth, "37:0 24:0")
	})
}

// The operator restarts while a pod plays. The pod's cable stays, and no
// other claim gets it.
func TestAClaimSurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		stop := w.startNode(t, stage, w.router)
		claim := w.allocate("sequencer", "midi="+synthDevice)
		before := w.mustPrepare(t, claim)
		w.router.take()

		stop()
		w.startNode(t, stage, w.router)
		w.expectDone(t)
		expectSame(t, "the environment", w.mustPrepare(t, claim), before)
		w.expectDone(t)
		w.mustPrepare(t, w.allocate("other", "midi="+synthDevice))
		w.expectConnected(t, "36:0 24:0", "37:0 24:0")

		w.unprepare(t, claim)
		w.expectDone(t, "connect 37:0 24:0", "disconnect 36:0 24:0", "silence 24:0")
	})
}

// The pod keeps its cable, and plays again when the instrument is back.
// Meanwhile no new pod can have the port.
func TestAClaimOutlivesALooseCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		claim := w.allocate("sequencer", "midi="+synthDevice)
		w.mustPrepare(t, claim)
		rest := []string{keysDevice, "usb-09e8-0049-3-9-port-1-destination"}
		slices.Sort(rest)

		w.router.unplug(t, 2)
		settle()
		expectSame(t, "the slice", w.offered(t), append(slices.Clone(rest), synthDevice+" midi.liken.sh/disconnected:NoSchedule"))
		w.expectConnected(t)

		w.router.plug(t, 3, "3-4", synthesizer)
		settle()
		w.expectConnected(t, "36:0 28:0")
		expectSame(t, "the slice", w.offered(t), append(slices.Clone(rest), synthDevice, "usb-1397-00d4-0123-port-1-source"))

		w.router.unplug(t, 3)
		settle()
		w.unprepare(t, claim)
		expectSame(t, "the slice", w.offered(t), rest)
	})
}

// The program in the pod can be a synthesizer too, and it would hold the
// note that the keyboard didn't end.
func TestAPodHearsTheSilenceOfAnUnpluggedKeyboard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		w.mustPrepare(t, w.allocate("softsynth", "midi="+keysDevice))
		w.router.take()
		w.router.unplug(t, 1)
		settle()
		w.expectDone(t, "silence 36:0")
	})
}

// The keyboard leaves while no operator runs, with a key down. The status of
// a MidiPort doesn't have the connections to a pod.
func TestAPodHearsTheSilenceOfAKeyboardThatLeftDuringARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocate("softsynth", "midi="+keysDevice))
		w.router.take()
		stop()
		w.router.unplug(t, 1)
		w.startNode(t, stage, w.router)
		w.expectDone(t, "silence 36:0")
	})
}

// A claim gets all of its cables or none, and the message says what to
// do.
func TestAClaimWaitsForAFreeCable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		three := w.allocate("three", "a="+synthDevice, "b="+synthDevice, "c="+synthDevice)
		w.mustPrepare(t, three)
		w.router.take()

		two := w.allocate("two", "synth="+synthOutDevice, "keys="+keysDevice)
		_, _, refused := w.prepare(t, two)
		if want := `needs 2 virtual MIDI cables, and 1 of the machine's 4 are free`; !strings.Contains(refused, want) {
			t.Errorf("the message is %q, want it to contain %q", refused, want)
		}
		if want := `snd_virmidi.enable to "1,1"`; !strings.Contains(refused, want) {
			t.Errorf("the message is %q, want it to contain %q", refused, want)
		}
		w.expectDone(t)

		w.unprepare(t, three)
		w.mustPrepare(t, two)
	})
}

func TestAMachineWithoutCablesSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.startNode(t, stage, w.router)
		_, _, refused := w.prepare(t, w.allocate("sequencer", "midi="+synthDevice))
		if want := "add the module snd_virmidi to spec.modules"; !strings.Contains(refused, want) {
			t.Errorf("the message is %q, want it to contain %q", refused, want)
		}
	})
}

// The kernel refuses the connection while another program has the output
// open. The pod waits, with the reason in its Events, and holds no cable.
func TestAPortThatRefusesTheCableIsReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		synth := sequencer.Address{Client: clientOf(2)}
		w.router.setBusy(synth, true)
		claim := w.allocate("sequencer", "keys="+keysDevice, "midi="+synthDevice)
		if _, _, refused := w.prepare(t, claim); !strings.Contains(refused, "in use") {
			t.Errorf("the message is %q, want it to say that the port is in use", refused)
		}
		// No silence, because the pod played nothing yet.
		w.expectDone(t, "connect 20:0 36:0", "disconnect 20:0 36:0")
		w.router.setBusy(synth, false)
		w.mustPrepare(t, claim)
		w.expectConnected(t, "20:0 36:0", "36:0 24:0")
	})
}

// A port that went after the scheduler chose it has no cable to give.
func TestAClaimOnAnUnpluggedPortWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		w.router.unplug(t, 2)
		settle()
		claim := w.allocate("sequencer", "midi="+synthDevice)
		if _, _, refused := w.prepare(t, claim); !strings.Contains(refused, synthDevice+" isn't plugged in") {
			t.Errorf("the message is %q, want it to name the port", refused)
		}
		w.router.plug(t, 2, "3-10", synthesizer)
		settle()
		w.mustPrepare(t, claim)
	})
}

// The machine restarted, the cables have another card number, and the
// file of the claim is still there.
func TestAClaimGetsNewCablesAfterTheMachineRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		stop := w.startNode(t, stage, w.router)
		claim := w.allocate("sequencer", "midi="+synthDevice)
		w.mustPrepare(t, claim)
		stop()
		w.router.removeCables(t, 5)
		w.router.addCables(t, 6, 4)
		w.startNode(t, stage, w.router)
		expectSame(t, "the environment", w.mustPrepare(t, claim), []string{"MIDI_DEVICE_MIDI=/dev/snd/midiC6D0", "MIDI_DEVICE_MIDI_1=/dev/snd/midiC6D0"})
		w.expectConnected(t, "40:0 24:0")
	})
}

// The scheduler finds a port with the expression that a MidiConnection
// has, and matchAttribute joins the two directions of one instrument.
func TestTheSliceOffersEveryPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		slice := stored[resourceslice.Slice[resourceapi.Device]](t, w.api, resourceslice.Path, "stage-midi.liken.sh")
		selector := newSelectors().compile(synthSelector)
		var matched, instruments []string
		for _, device := range slice.Spec.Devices {
			if device.AllowMultipleAllocations == nil || !*device.AllowMultipleAllocations {
				t.Errorf("%s can't be shared", device.Name)
			}
			matches, _, err := selector.DeviceMatches(t.Context(), cel.Device{Driver: slice.Spec.Driver, Attributes: device.Attributes})
			must(t, err)
			if matches {
				matched = append(matched, device.Name)
				instruments = append(instruments, *device.Attributes["device"].StringValue)
			}
		}
		expectSame(t, "the ports of the synthesizer", matched, []string{synthDevice, "usb-1397-00d4-0123-port-1-source"})
		expectSame(t, "their instrument", slices.Compact(instruments), []string{"stage-usb-1397-00d4-0123"})

		writes := w.api.writeCount()
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := w.api.writeCount() - writes; got != 0 {
			t.Errorf("the operator wrote %d times while nothing changed, want none", got)
		}

		w.api.remove(resourceslice.Path, "stage-midi.liken.sh")
		settle()
		if got := len(w.offered(t)); got != 4 {
			t.Errorf("the slice came back with %d devices, want 4", got)
		}
	})
}

func TestTheVariablesOfARequest(t *testing.T) {
	cases := []struct {
		name     string
		requests []string
		want     []string
	}{
		{"one device", []string{"synth"}, []string{"MIDI_DEVICE_SYNTH=/dev/snd/midiC5D0", "MIDI_DEVICE_SYNTH_1=/dev/snd/midiC5D0"}},
		{"several devices", []string{"all", "all"}, []string{
			"MIDI_DEVICE_ALL=/dev/snd/midiC5D0", "MIDI_DEVICE_ALL_1=/dev/snd/midiC5D0", "MIDI_DEVICE_ALL_2=/dev/snd/midiC5D1",
		}},
		{"a request with alternatives", []string{"left-hand/organ"}, []string{"MIDI_DEVICE_LEFT_HAND=/dev/snd/midiC5D0", "MIDI_DEVICE_LEFT_HAND_1=/dev/snd/midiC5D0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var holds []hold
			for index, request := range c.requests {
				holds = append(holds, hold{Request: request, Cable: cable{5, index}})
			}
			devices, err := cdiDevices("uid", holds)
			must(t, err)
			var got []string
			for _, device := range devices {
				got = append(got, device.ContainerEdits.Env...)
			}
			slices.Sort(got)
			expectSame(t, "the environment", got, c.want)
		})
	}
}

// The runtime copies the mode of the machine's node, 0600, and gives the
// node to root or to securityContext.runAsUser. A Sequencer's pod names no
// user, because the image has its own. Its one cable serves both requests.
func TestAProgramOpensItsCableAsTheUserOfItsImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := drumming(t)
		w.mustPrepare(t, w.allocate("recorder", "in="+drumsDevice()))
		paths, err := filepath.Glob(filepath.Join(w.router.cdi(), "*"+cdiSuffix))
		must(t, err)
		var nodes []string
		for _, path := range paths {
			body, err := os.ReadFile(path)
			must(t, err)
			var file cdiSpec
			must(t, json.Unmarshal(body, &file))
			for _, device := range file.Devices {
				for _, node := range device.ContainerEdits.DeviceNodes {
					nodes = append(nodes, fmt.Sprintf("%s %#o", node.Path, node.FileMode))
				}
			}
		}
		slices.Sort(nodes)
		expectSame(t, "the nodes", nodes, []string{
			"/dev/snd/controlC7 0", "/dev/snd/controlC7 0666", "/dev/snd/midiC7D0 0666", "/dev/snd/midiC7D1 0",
		})
	})
}
