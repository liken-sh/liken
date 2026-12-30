package main

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"testing/synctest"
	"time"

	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
)

// recordMute puts what the release 2026.12.30-006 kept in the file of a claim
// under the name muted. That release read it before the status of the MidiPort.
func (w *world) recordMute(t *testing.T, claim *drav1.Claim, muted bool) {
	t.Helper()
	path := cdiFile(w.router.cdi(), claim.Uid)
	body, err := os.ReadFile(path)
	must(t, err)
	var spec cdiSpec
	must(t, json.Unmarshal(body, &spec))
	for _, device := range spec.Devices {
		var record map[string]any
		must(t, json.Unmarshal([]byte(device.Annotations[holdAnnotation]), &record))
		record["muted"] = muted
		changed, err := json.Marshal(record)
		must(t, err)
		device.Annotations[holdAnnotation] = string(changed)
	}
	body, err = json.Marshal(spec)
	must(t, err)
	must(t, os.WriteFile(path, body, 0o644))
}

// Somebody goes back to the release 2026.12.30-005, mutes or unmutes the drums
// there, and upgrades again. That release writes the status and not the file.
func TestAMuteOfAnEarlierReleaseWinsOverAnOlderFile(t *testing.T) {
	for muted, want := range map[bool][]string{true: nil, false: {drumsToSynth}} {
		t.Run(fmt.Sprintf("muted: %t", muted), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				sequencer := drums()
				sequencer.Spec.Muted = muted
				w.api.put(sequencersIn, "drums", sequencer)
				stop := w.startNode(t, stage, w.router)
				claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
				w.mustPrepare(t, claim)
				settle()
				stop()
				w.recordMute(t, claim, !muted)
				w.api.forbid(sequencersIn, true)
				w.startNode(t, stage, w.router)
				waitFor(time.Minute)
				w.expectConnected(t, want...)
			})
		})
	}
}

// With the clock running, a mute that is out of date would last until the next bar.
func TestAnOlderFileCutsNoNoteWhileTheClockRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		stop := w.startNode(t, stage, w.router)
		claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
		w.mustPrepare(t, claim)
		e := w.startEngine(t)
		e.play(2)
		stop()
		w.recordMute(t, claim, true)
		w.router.take()
		go e.sendTicks(100)
		w.startNode(t, stage, w.router)
		w.expectDone(t, shuffle)
		time.Sleep(4 * time.Second)
	})
}

// The machine has no room for the file when a person mutes or unmutes the drums.
func TestARestartKeepsAMuteWhoseFileCouldNotBeWritten(t *testing.T) {
	for muted, want := range map[bool][]string{true: nil, false: {drumsToSynth}} {
		t.Run(fmt.Sprintf("muted: %t", muted), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := band(t)
				sequencer := drums()
				sequencer.Spec.Muted = !muted
				w.api.put(sequencersIn, "drums", sequencer)
				stop := w.startNode(t, stage, w.router)
				claim := w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice)
				w.mustPrepare(t, claim)
				settle()
				must(t, os.Mkdir(cdiFile(w.router.cdi(), claim.Uid)+".tmp", 0o755))
				w.setMuted(t, muted)
				stop()
				w.api.forbid(sequencersIn, true)
				w.startNode(t, stage, w.router)
				waitFor(time.Minute)
				w.expectConnected(t, want...)
			})
		})
	}
}

// The file has the mute for as long as nothing else has it.
func TestTheFileHasAMuteUntilTheStatusHasIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := band(t)
		w.api.put(sequencersIn, "drums", drums())
		w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocateFor(t, "drums", "clock="+bandSource, "out="+synthDevice))
		settle()
		w.expectRecordedMute(t, "none")
		w.api.statusTakes = time.Second
		w.setMutedWithin(t, true)
		w.expectRecordedMute(t, "true")
		waitFor(time.Minute)
		w.expectRecordedMute(t, "none")

		// The MidiPort goes with its Sequencer, and the program plays on until
		// the kubelet has ended its pod.
		w.api.remove(sequencersIn, "drums")
		waitFor(time.Minute)
		w.expectRecordedMute(t, "true")
	})
}

func (w *world) expectRecordedMute(t *testing.T, want string) {
	t.Helper()
	claims, err := readHolds(w.router.cdi())
	must(t, err)
	for _, holds := range claims {
		for _, h := range holds {
			got := "none"
			if h.UnpublishedMute != nil {
				got = fmt.Sprint(*h.UnpublishedMute)
			}
			if h.Sequencer != "" && got != want {
				t.Errorf("the mute in the file is %s, want %s", got, want)
			}
		}
	}
}
