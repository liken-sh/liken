package main

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// radioReconciler builds a reconciler on a machine with a Bluetooth
// radio and one paired speaker, and with the device files in /dev/snd
// that the test names.
func radioReconciler(t *testing.T, api *slicePublishFixture, nodes ...string) *reconciler {
	t.Helper()
	operator := testReconciler(t, api, staticGraph(speakerGraph(map[string]bluezSink{
		testSpeakerAddress: {Node: testSpeakerNode, Codec: "sbc"},
	})), nodes...)
	operator.speakers = func() (map[string]speaker, error) { return testSpeakers(), nil }
	return operator
}

// The claim of the operator's pod also matches the media bus of a
// Bluetooth radio, so the pod runs on a machine with a radio and no
// sound card. A sound card with no PCM device, such as a USB MIDI
// interface, gives the same empty read.
func TestAMachineWithARadioAndNoPCMDevicePublishesItsSpeaker(t *testing.T) {
	for name, nodes := range map[string][]string{
		"no sound card":             nil,
		"a card with no PCM device": {"controlC0", "timer", "seq"},
	} {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{}
			operator := radioReconciler(t, api, nodes...)

			if err := operator.reconcile(t.Context()); err != nil {
				t.Fatalf("running the pass: %v", err)
			}
			if api.created == nil {
				t.Fatal("the pass created no ResourceSlice, want one with the paired speaker")
			}
			devices := api.created.Spec.Devices
			if len(devices) != 1 || devices[0].Name != testSpeakerName || len(devices[0].Taints) != 0 {
				t.Errorf("devices = %+v, want only %s with no taint", devices, testSpeakerName)
			}
		})
	}
}

// A slice with only the speaker would delete the card's devices, which
// prepared claims still name. So a failed read of the sound devices
// must not pass for a machine with no sound card.
func TestAFailedCardReadLeavesTheSliceAloneOnAMachineWithARadio(t *testing.T) {
	cases := map[string]func(t *testing.T, operator *reconciler){
		"the read returns an error": func(_ *testing.T, operator *reconciler) {
			operator.cardRead = func() ([]alsaEndpoint, error) { return nil, errors.New("input/output error") }
		},
		"the directory is missing": func(t *testing.T, _ *reconciler) {
			sndDir = filepath.Join(t.TempDir(), "absent")
		},
		"the directory is empty": func(t *testing.T, _ *reconciler) {
			sndDir = t.TempDir()
		},
		"the declaration does not parse": func(t *testing.T, operator *reconciler) {
			sndDir = t.TempDir()
			operator.declared = "context.objects = ["
		},
	}
	for name, breakRead := range cases {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
			operator := radioReconciler(t, api, "pcmC0D0p")
			breakRead(t, operator)

			if err := operator.reconcile(t.Context()); err != nil {
				t.Fatalf("running the pass: %v", err)
			}
			operator.taintEverything(t.Context())
			if len(api.requests) != 0 {
				t.Errorf("a failed card read sent %v to the API server, want no request", api.requests)
			}
		})
	}
}

// The container keeps the device files of a card that is switched off
// or unplugged, and sysfs no longer has the card. The lab fixture has
// no card 7.
func TestASpeakerStaysPublishedWhileTheOnlySoundCardIsSwitchedOff(t *testing.T) {
	api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
	operator := radioReconciler(t, api, "controlC7", "pcmC7D0p")

	if err := operator.reconcile(t.Context()); err != nil {
		t.Fatalf("running the pass: %v", err)
	}
	if api.updated == nil {
		t.Fatal("the pass wrote no ResourceSlice, want one with the paired speaker")
	}
	devices := api.updated.Spec.Devices
	if len(devices) != 1 || devices[0].Name != testSpeakerName || len(devices[0].Taints) != 0 {
		t.Errorf("devices = %+v, want only %s with no taint", devices, testSpeakerName)
	}
}

func TestTaintEverythingTaintsTheSpeakerOfAMachineWithNoSoundCard(t *testing.T) {
	api := &slicePublishFixture{}
	operator := radioReconciler(t, api)

	operator.taintEverything(t.Context())

	if api.created == nil {
		t.Fatal("taintEverything wrote no slice, want the speaker tainted")
	}
	devices := api.created.Spec.Devices
	if len(devices) != 1 || len(devices[0].Taints) != 2 {
		t.Errorf("devices = %+v, want the speaker with the disconnected and no-sink taints", devices)
	}
}

// A machine with a radio, no sound card, and no paired speaker has
// nothing to publish. That is not a failed write, so the pass must not
// wait to try again.
func TestAMachineWithNoPCMDeviceAndNoPairedSpeakerWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &slicePublishFixture{}
		operator := radioReconciler(t, api)
		operator.speakers = func() (map[string]speaker, error) { return nil, nil }

		start := time.Now()
		if err := operator.reconcile(t.Context()); err != nil {
			t.Fatalf("running the pass: %v", err)
		}
		if waited := time.Since(start); waited != 0 {
			t.Errorf("the pass took %s, want no wait for a retry", waited)
		}
		if writes := api.writes(); len(writes) != 0 {
			t.Errorf("the pass sent %v to the API server, want no write", writes)
		}
	})
}
