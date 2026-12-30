package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/unix"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/cel"
)

func TestTheNodeClaimsEveryVirtualCableCard(t *testing.T) {
	template := readManifest[resourceapi.ResourceClaimTemplate](t, "deploy/node.yaml", "kind: ResourceClaimTemplate")
	request := template.Spec.Spec.Devices.Requests[0].Exactly
	if template.Name != "midi-router-and-cables" || request.AllocationMode != resourceapi.DeviceAllocationModeAll || request.Count != 0 {
		t.Errorf("%s requests %+v, want all routers and virtual cables under a new template name", template.Name, request)
	}
	class := readManifest[resourceapi.DeviceClass](t, "deploy/deviceclass.yaml", "name: "+request.DeviceClassName+"\n")
	compiled := newSelectors().compile(class.Spec.Selectors[0].CEL.Expression)
	if compiled.Error != nil {
		t.Fatal(compiled.Error)
	}
	cases := []struct {
		name, driver, kernel string
		midi, want           bool
	}{
		{"a virtual cable card", "liken.sh", "snd_virmidi", true, true},
		{"a physical interface", "liken.sh", "snd-usb-audio", true, false},
		{"a card without MIDI", "liken.sh", "snd_virmidi", false, false},
		{"another driver", "other.example", "snd_virmidi", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			device := cel.Device{Driver: c.driver, Attributes: map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{
				"driver": {StringValue: &c.kernel}, "midi.liken.sh/supportsMidi": {BoolValue: &c.midi},
			}}
			got, _, err := compiled.DeviceMatches(t.Context(), device)
			must(t, err)
			if got != c.want {
				t.Errorf("the class matches %v, want %v", got, c.want)
			}
		})
	}
}

func TestAClaimResetsEachNewCableAndKeepsTheProgramsSettings(t *testing.T) {
	cases := []struct {
		name     string
		requests []string
		want     []cable
	}{
		{"a cable for each port", []string{"in=" + keysDevice, "more=" + synthOutDevice}, []cable{{5, 0}, {5, 1}, {5, 0}}},
		{"one cable for both directions", []string{"in=" + keysDevice, "out=" + synthDevice}, []cable{{5, 0}, {5, 0}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := claiming(t)
				var reset []cable
				w.driver.node.reset = func(c cable) error { reset = append(reset, c); return nil }
				claim := w.allocate("first", c.requests...)
				w.mustPrepare(t, claim)
				w.mustPrepare(t, claim)
				w.unprepare(t, claim)
				w.mustPrepare(t, w.allocate("next", "in="+keysDevice))
				if !slices.Equal(reset, c.want) {
					t.Errorf("reset %v, want %v", reset, c.want)
				}
			})
		})
	}
}

func TestAClaimOnlyResetsTheCableThatWasReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 1)
		w.router.addCables(t, 6, 1)
		stop := w.startNode(t, stage, w.router)
		claim := w.allocate("both", "keys="+keysDevice, "synth="+synthOutDevice)
		w.mustPrepare(t, claim)
		stop()
		w.router.removeCables(t, 5)
		w.router.addCables(t, 7, 1)
		w.startNode(t, stage, w.router)
		var reset []cable
		w.driver.node.reset = func(c cable) error { reset = append(reset, c); return nil }
		w.mustPrepare(t, claim)
		if want := []cable{{7, 0}}; !slices.Equal(reset, want) {
			t.Errorf("reset %v, want %v", reset, want)
		}
		w.expectConnected(t, "20:0 44:0", "24:0 40:0")
	})
}

func TestAFailedResetMakesNoConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		claim := w.allocate("both", "keys="+keysDevice, "synth="+synthOutDevice)
		w.driver.node.reset = func(c cable) error { return map[int]error{1: unix.EACCES}[c.Device] }
		_, _, refused := w.prepare(t, claim)
		if !strings.Contains(refused, "/dev/snd/midiC5D1") || !strings.Contains(refused, "permission denied") {
			t.Errorf("got %q, want the cable and the reason", refused)
		}
		w.expectDone(t)
		w.driver.node.reset = func(cable) error { return nil }
		w.mustPrepare(t, claim)
		w.expectConnected(t, "20:0 36:0", "24:0 37:0")
	})
}

func TestAMissingCableInTheNodePodSaysHowToGetIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		w.driver.node.reset = func(cable) error { return unix.ENOENT }
		_, _, refused := w.prepare(t, w.allocate("keys", "in="+keysDevice))
		if !strings.Contains(refused, "replace the midi-operator-node pod") || !strings.Contains(refused, "/dev/snd/midiC5D0") {
			t.Errorf("got %q, want the cable and the remedy", refused)
		}
		w.expectDone(t)
	})
}
