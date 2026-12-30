package main

// Which cables a claim gets, what the operator records about them, and
// how many are left.

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	resourceapi "k8s.io/api/resource/v1"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/kubernetes/resourceslice"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// One cable carries both directions, so a program that follows one port
// and plays another needs only one. Any other claim has a cable for each
// port, because two ports in one direction would be mixed.
func TestTheCablesOfAClaim(t *testing.T) {
	cases := []struct {
		name      string
		requests  []string
		variables []string
		connected []string
	}{
		{
			"a source and a destination", []string{"in=" + keysDevice, "out=" + synthDevice},
			[]string{"MIDI_DEVICE_IN=/dev/snd/midiC5D0", "MIDI_DEVICE_OUT=/dev/snd/midiC5D0"},
			[]string{"20:0 36:0", "36:0 24:0"},
		},
		{
			"two sources", []string{"keys=" + keysDevice, "synth=" + synthOutDevice},
			[]string{"MIDI_DEVICE_KEYS=/dev/snd/midiC5D0", "MIDI_DEVICE_SYNTH=/dev/snd/midiC5D1"},
			[]string{"20:0 36:0", "24:0 37:0"},
		},
		{
			"one destination twice", []string{"a=" + synthDevice, "b=" + synthDevice},
			[]string{"MIDI_DEVICE_A=/dev/snd/midiC5D0", "MIDI_DEVICE_B=/dev/snd/midiC5D1"},
			[]string{"36:0 24:0", "37:0 24:0"},
		},
		{
			"two sources and a destination", []string{"keys=" + keysDevice, "synth=" + synthOutDevice, "out=" + synthDevice},
			[]string{"MIDI_DEVICE_KEYS=/dev/snd/midiC5D0", "MIDI_DEVICE_OUT=/dev/snd/midiC5D2", "MIDI_DEVICE_SYNTH=/dev/snd/midiC5D1"},
			[]string{"20:0 36:0", "24:0 37:0", "38:0 24:0"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := claiming(t)
				claim := w.allocate("sequencer", c.requests...)
				environment := w.mustPrepare(t, claim)
				// The numbered variable of each request has the same value.
				named := slices.DeleteFunc(environment, func(each string) bool { return strings.Contains(each, "_1=") })
				expectSame(t, "the environment", named, c.variables)
				w.expectConnected(t, c.connected...)
				w.unprepare(t, claim)
				w.expectConnected(t)
			})
		})
	}
}

// released prepares a claim as the release 2026.12.29-001 did, with a
// cable for each of its two ports.
func (w *world) released(t *testing.T) *drav1.Claim {
	t.Helper()
	claim := w.allocate("sequencer", "to-synth="+synthDevice, "keys="+keysDevice)
	body, err := os.ReadFile("testdata/claim-2026.12.29-001.json")
	must(t, err)
	must(t, os.MkdirAll(w.router.cdi(), 0o755))
	must(t, os.WriteFile(cdiFile(w.router.cdi(), claim.Uid), []byte(strings.ReplaceAll(string(body), "uid-sequencer-10", claim.Uid)), 0o644))
	return claim
}

// A pod plays on through an upgrade of the operator, with the two cables
// that it has.
func TestAClaimOfAnEarlierReleaseKeepsItsCables(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		claim := w.released(t)
		keys, synth := sequencer.Address{Client: clientOf(1)}, sequencer.Address{Client: clientOf(2)}
		w.router.join(cableAt(5, 0), synth)
		w.router.join(keys, cableAt(5, 1))
		w.startNode(t, stage, w.router)
		w.expectFree(t, 2)

		w.driver.node.reset = func(c cable) error { t.Errorf("reset %s, which a program has open", c); return nil }
		expectSame(t, "the environment", w.mustPrepare(t, claim), []string{
			"MIDI_DEVICE_KEYS=/dev/snd/midiC5D1", "MIDI_DEVICE_KEYS_1=/dev/snd/midiC5D1",
			"MIDI_DEVICE_TO_SYNTH=/dev/snd/midiC5D0", "MIDI_DEVICE_TO_SYNTH_1=/dev/snd/midiC5D0",
		})
		w.expectDone(t)
		w.unprepare(t, claim)
		w.expectDone(t, "disconnect 36:0 24:0", "disconnect 20:0 37:0", "silence 24:0")
		w.expectFree(t, 4)
	})
}

// One of the two cables of an earlier release is gone after a restart of
// the machine. The other one serves both ports then, and keeps the
// settings of the program.
func TestAClaimOfAnEarlierReleaseSharesTheCableThatIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 1)
		claim := w.released(t)
		w.startNode(t, stage, w.router)
		w.driver.node.reset = func(c cable) error { t.Errorf("reset %s, which the claim has already", c); return nil }
		expectSame(t, "the environment", w.mustPrepare(t, claim), []string{
			"MIDI_DEVICE_KEYS=/dev/snd/midiC5D0", "MIDI_DEVICE_KEYS_1=/dev/snd/midiC5D0",
			"MIDI_DEVICE_TO_SYNTH=/dev/snd/midiC5D0", "MIDI_DEVICE_TO_SYNTH_1=/dev/snd/midiC5D0",
		})
		w.expectConnected(t, "20:0 36:0", "36:0 24:0")
	})
}

// The hold of the release 2026.12.29-001, which must be able to read the
// files of this one after a rollback.
type releasedHold struct {
	Request string   `json:"request"`
	Pool    string   `json:"pool"`
	Device  string   `json:"device"`
	ShareID string   `json:"shareID,omitempty"`
	Cable   cable    `json:"cable"`
	Port    midiPort `json:"port"`
}

func TestTheRecordOfAClaimNamesTheClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		claim := w.allocate("sequencer", "keys="+keysDevice)
		w.mustPrepare(t, claim)
		holds, err := readHolds(w.router.cdi())
		must(t, err)
		held := holds[claim.Uid]
		if len(held) != 1 || held[0].Claim != (claimName{"studio", "sequencer"}) {
			t.Fatalf("the record is %+v, want one device of the claim studio/sequencer", held)
		}

		body, err := os.ReadFile(cdiFile(w.router.cdi(), claim.Uid))
		must(t, err)
		var spec cdiSpec
		must(t, json.Unmarshal(body, &spec))
		var earlier releasedHold
		must(t, json.Unmarshal([]byte(spec.Devices[0].Annotations["midi.liken.sh/hold"]), &earlier))
		if earlier.Request != "keys" || earlier.Pool != stage || earlier.Device != keysDevice || earlier.Cable != (cable{5, 0}) || earlier.Port.Metadata.Name != keysPort {
			t.Errorf("the earlier release reads %+v, want the keyboard on the cable 5-0", earlier)
		}
	})
}

// expectFree checks that every device of the machine says how many cables
// are free.
func (w *world) expectFree(t *testing.T, want int64) {
	t.Helper()
	slice := stored[resourceslice.Slice[resourceapi.Device]](t, w.api, resourceslice.Path, "stage-midi.liken.sh")
	for _, device := range slice.Spec.Devices {
		if got := device.Attributes["freeCables"].IntValue; got == nil || *got != want {
			t.Errorf("%s has the attribute freeCables %v, want %d", device.Name, device.Attributes["freeCables"], want)
		}
	}
}

// Another operator reads in the slice whether a claim can be met. The
// slice is written only when the number changes.
func TestTheSliceSaysHowManyCablesAreFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		stop := w.startNode(t, stage, w.router)
		w.expectFree(t, 0)
		w.router.addCables(t, 5, 4)
		settle()
		w.expectFree(t, 4)

		writes := w.api.writeCount()
		three := w.allocate("three", "a="+synthDevice, "b="+synthDevice, "c="+keysDevice)
		w.mustPrepare(t, three)
		w.expectFree(t, 1)
		w.mustPrepare(t, w.allocate("both", "in="+keysDevice, "out="+synthDevice))
		w.expectFree(t, 0)
		if _, _, refused := w.prepare(t, w.allocate("late", "midi="+synthDevice)); refused == "" {
			t.Error("a claim got a cable that isn't free")
		}
		stop()
		w.startNode(t, stage, w.router)
		w.expectFree(t, 0)
		w.unprepare(t, three)
		w.expectFree(t, 3)
		if got := w.api.writeCount() - writes; got != 3 {
			t.Errorf("the operator wrote %d times, want once for each claim that came or went", got)
		}
	})
}

// A cable is free after its claim ends, so it must be connected to
// nothing by then, whoever made the connection.
func TestAReleasedCableFeedsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		claim := w.allocate("sequencer", "midi="+synthDevice)
		w.mustPrepare(t, claim)
		w.router.take()
		// The kernel hasn't announced this connection yet.
		w.router.mu.Lock()
		w.router.connections[sequencer.Connection{From: cableAt(5, 0), To: sequencer.Address{Client: clientOf(1)}}] = true
		w.router.mu.Unlock()
		w.unprepare(t, claim)
		w.expectDone(t, "disconnect 36:0 20:0", "disconnect 36:0 24:0", "silence 20:0", "silence 24:0")
	})
}

// A claim that may use only some of the cards gets none of the others'
// cables, and is told of none.
func TestTheFreeCablesOfSomeCards(t *testing.T) {
	r := newFakeRouter(t)
	r.addCables(t, 5, 2)
	r.addCables(t, 6, 2)
	r.addCables(t, 7, 1)
	found, _, err := readInventory(t.Context(), r, stage, r.sysfs)
	must(t, err)
	holds := map[string][]hold{"one": {{Cable: cable{5, 0}}, {Cable: cable{6, 1}}}}
	cases := []struct {
		name  string
		cards []int
		want  []cable
	}{
		{"every card", found.cards(), []cable{{5, 1}, {6, 0}, {7, 0}}},
		{"from the second card on", found.cards()[1:], []cable{{6, 0}, {7, 0}}},
		{"no card", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := found.freeCables(holds, c.cards); !slices.Equal(got, c.want) {
				t.Errorf("the free cables are %v, want %v", got, c.want)
			}
		})
	}
}
