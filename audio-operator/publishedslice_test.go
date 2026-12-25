package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// store makes the fixture serve the slice that the operator last wrote,
// and clears its record of requests.
func (f *slicePublishFixture) store() {
	if f.updated != nil {
		f.existing = f.updated
	} else if f.created != nil {
		f.existing = f.created
	}
	f.created, f.updated, f.requests = nil, nil, nil
}

func (f *slicePublishFixture) writes() []string {
	return slices.DeleteFunc(slices.Clone(f.requests), func(request string) bool {
		return strings.HasPrefix(request, "GET ")
	})
}

// published runs one pass and stores the slice that it writes, so the
// operator that the test starts next finds that slice.
func published(t *testing.T, operator *reconciler, api *slicePublishFixture) {
	t.Helper()
	runPass(t, operator)
	if api.created == nil {
		t.Fatal("the first pass created no slice, want one")
	}
	api.store()
}

func runPass(t *testing.T, operator *reconciler) {
	t.Helper()
	if err := operator.reconcile(t.Context()); err != nil {
		t.Fatalf("running the pass: %v", err)
	}
}

func noSpeakers() (map[string]speaker, error) { return map[string]speaker{}, nil }

func noAdapter() (map[string]speaker, error) { return nil, ErrNoAdapter }

func goneTaints() []DeviceTaint {
	return []DeviceTaint{
		{Key: disconnectedTaint, Effect: "NoExecute"},
		{Key: noSinkTaint, Effect: "NoSchedule"},
	}
}

// deviceNamed returns the device in the slice, and fails the test when
// the slice does not list it.
func deviceNamed(t *testing.T, slice *ResourceSlice, name string) SliceDevice {
	t.Helper()
	if slice == nil {
		t.Fatalf("the pass wrote no slice, want one with %s", name)
	}
	i := slices.IndexFunc(slice.Spec.Devices, func(d SliceDevice) bool { return d.Name == name })
	if i < 0 {
		t.Fatalf("devices = %+v, want %s among them", slice.Spec.Devices, name)
	}
	return slice.Spec.Devices[i]
}

// With no sound card, the last speaker is the slice's last device, and
// the operator never deletes the slice. Without a taint, the scheduler
// would allocate the unpaired speaker to a new claim.
func TestTheLastSpeakerIsTaintedWhenItIsUnpaired(t *testing.T) {
	for name, nodes := range map[string][]string{
		"no sound card":            nil,
		"a card that is unplugged": {"controlC7", "pcmC7D0p"},
	} {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{}
			operator := radioReconciler(t, api, nodes...)
			published(t, operator, api)

			operator.speakers = noSpeakers
			runPass(t, operator)

			gone := deviceNamed(t, api.updated, testSpeakerName)
			if !reflect.DeepEqual(gone.Taints, goneTaints()) {
				t.Errorf("the unpaired speaker has %+v, want %+v", gone.Taints, goneTaints())
			}
			if connected := gone.Attributes["connected"].Bool; connected == nil || *connected {
				t.Errorf("connected = %+v, want false", gone.Attributes["connected"])
			}
			if _, playing := gone.Attributes[nodeNameAttribute]; playing {
				t.Error("the unpaired speaker still names a PipeWire node, want none")
			}
		})
	}
}

func TestAnUnpairedSpeakerIsTaintedOnce(t *testing.T) {
	api := &slicePublishFixture{}
	operator := radioReconciler(t, api)
	published(t, operator, api)
	operator.speakers = noSpeakers
	runPass(t, operator)
	deviceNamed(t, api.updated, testSpeakerName)
	api.store()

	for range 3 {
		runPass(t, operator)
	}
	if writes := api.writes(); len(writes) != 0 {
		t.Errorf("the later passes sent %v, want no write", writes)
	}

	restarted := radioReconciler(t, api)
	restarted.speakers = noSpeakers
	runPass(t, restarted)
	if writes := api.writes(); len(writes) != 0 {
		t.Errorf("a restarted operator sent %v, want no write", writes)
	}
}

func TestAnUnpairedSpeakerIsTaintedAfterARefusedWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &slicePublishFixture{}
		operator := radioReconciler(t, api)
		published(t, operator, api)
		operator.speakers = noSpeakers
		// publish tries each write twice.
		api.refuseUpdates = 2
		runPass(t, operator)

		runPass(t, operator)

		if gone := deviceNamed(t, api.updated, testSpeakerName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
			t.Errorf("the unpaired speaker has %+v, want %+v", gone.Taints, goneTaints())
		}
	})
}

func TestASpeakerPairedAgainReplacesTheTaintedDevice(t *testing.T) {
	api := &slicePublishFixture{}
	operator := radioReconciler(t, api)
	paired := operator.speakers
	published(t, operator, api)
	operator.speakers = noSpeakers
	runPass(t, operator)
	api.store()

	operator.speakers = paired
	runPass(t, operator)
	if back := deviceNamed(t, api.updated, testSpeakerName); len(back.Taints) != 0 {
		t.Errorf("the speaker that was paired again has %+v, want no taint", back.Taints)
	}
	api.store()

	operator.speakers = noSpeakers
	runPass(t, operator)
	if gone := deviceNamed(t, api.updated, testSpeakerName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
		t.Errorf("the speaker that was unpaired again has %+v, want %+v", gone.Taints, goneTaints())
	}
}

// The slice lists the output of a sound card. Each case has nothing to
// publish and no proof that the output is gone, so a taint would evict
// a pod that can still use it.
func TestAnEmptyPassLeavesADeviceAloneWithoutProofThatItIsGone(t *testing.T) {
	cases := map[string]struct {
		nodes    []string
		speakers func() (map[string]speaker, error)
	}{
		"BlueZ does not respond":            {nil, noAdapter},
		"the card's identity is unreadable": {[]string{"controlC7", "pcmC7D0p"}, noSpeakers},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
			operator := radioReconciler(t, api, c.nodes...)
			operator.speakers = c.speakers

			runPass(t, operator)
			if writes := api.writes(); len(writes) != 0 {
				t.Errorf("the pass sent %v, want no write", writes)
			}
		})
	}
}

// The media bus can respond before bluetoothd has an adapter. An
// operator that has just started then has no earlier read of the paired
// speakers, and the slice of the operator before it lists them.
func TestARestartedOperatorKeepsThePublishedSpeakersUntilBlueZResponds(t *testing.T) {
	cases := map[string]struct {
		sinks map[string]bluezSink
		want  []DeviceTaint
	}{
		"PipeWire has the speaker's node": {
			map[string]bluezSink{testSpeakerAddress: {Node: testSpeakerNode, Codec: "sbc"}}, nil},
		"PipeWire has no node": {nil, goneTaints()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{}
			published(t, radioReconciler(t, api, "pcmC0D0p"), api)

			// The new card output makes the pass write the slice in both
			// cases, and shows that the card does not wait for BlueZ.
			restarted := radioReconciler(t, api, "pcmC0D0p", "pcmC0D3p")
			restarted.speakers = noAdapter
			restarted.graph = staticGraph(speakerGraph(c.sinks))
			runPass(t, restarted)

			kept := deviceNamed(t, api.updated, testSpeakerName)
			if !reflect.DeepEqual(kept.Taints, c.want) {
				t.Errorf("the speaker has %+v, want %+v", kept.Taints, c.want)
			}
			if name := kept.Attributes["name"].String; name == nil || *name != "Kitchen Speaker" {
				t.Errorf("name = %+v, want Kitchen Speaker", kept.Attributes["name"])
			}
			if len(api.updated.Spec.Devices) != 3 {
				t.Errorf("devices = %+v, want the speaker and both outputs of the card", api.updated.Spec.Devices)
			}
			api.store()

			restarted.speakers = noSpeakers
			runPass(t, restarted)
			if api.updated == nil || len(api.updated.Spec.Devices) != 2 {
				t.Errorf("after BlueZ reports no speaker, the slice is %+v, want only the card's outputs", api.updated)
			}
		})
	}
}

// A slice written without the speakers would withdraw them. A read that
// fails once must not make the card wait for the next pass, which can be
// backstopInterval later.
func TestARestartedOperatorReadsTheSliceAgainAfterAFailedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &slicePublishFixture{}
		published(t, radioReconciler(t, api, "pcmC0D0p"), api)
		restarted := radioReconciler(t, api, "pcmC0D0p", "pcmC0D3p")
		restarted.speakers = noAdapter
		api.refuseReads = 1

		runPass(t, restarted)

		deviceNamed(t, api.updated, testSpeakerName)
		if len(api.updated.Spec.Devices) != 3 {
			t.Errorf("devices = %+v, want the speaker and both outputs of the card", api.updated.Spec.Devices)
		}
	})
}

func TestARestartedOperatorWritesNothingWhileNeitherBlueZNorTheSliceIsReadable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &slicePublishFixture{}
		published(t, radioReconciler(t, api, "pcmC0D0p"), api)
		restarted := radioReconciler(t, api, "pcmC0D0p", "pcmC0D3p")
		restarted.speakers = noAdapter
		// A pass tries the read twice.
		api.refuseReads = 2

		runPass(t, restarted)
		if writes := api.writes(); len(writes) != 0 {
			t.Fatalf("the pass sent %v, want no write", writes)
		}

		runPass(t, restarted)
		deviceNamed(t, api.updated, testSpeakerName)
	})
}

// The card of an earlier pod is gone, and no speaker was ever
// published. Only a read of BlueZ that succeeds shows that the machine
// has nothing to publish.
func TestAGoneOutputIsTaintedWhenBlueZRespondsAgain(t *testing.T) {
	api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
	operator := radioReconciler(t, api)
	operator.speakers = noAdapter
	runPass(t, operator)

	operator.speakers = noSpeakers
	runPass(t, operator)

	if gone := deviceNamed(t, api.updated, testSinkName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
		t.Errorf("the output of the card that is gone has %+v, want %+v", gone.Taints, goneTaints())
	}
}

// taintEverything runs before the first pass when PipeWire never
// responds, so it also taints what the slice lists after the last
// speaker is unpaired.
func TestTaintEverythingTaintsASpeakerThatWasUnpaired(t *testing.T) {
	api := &slicePublishFixture{}
	published(t, radioReconciler(t, api), api)
	restarted := radioReconciler(t, api)
	restarted.speakers = noSpeakers

	restarted.taintEverything(t.Context())

	if gone := deviceNamed(t, api.updated, testSpeakerName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
		t.Errorf("the unpaired speaker has %+v, want %+v", gone.Taints, goneTaints())
	}
}

// The pod was replaced while the only card was unplugged, so the claim
// has no PCM device and the slice still lists the card's output. An
// output that left the slice with no taint would not evict the pod that
// holds it.
func TestAGoneOutputIsTaintedBesideAPairedSpeaker(t *testing.T) {
	api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
	operator := radioReconciler(t, api)

	runPass(t, operator)

	if gone := deviceNamed(t, api.updated, testSinkName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
		t.Errorf("the output of the card that is gone has %+v, want %+v", gone.Taints, goneTaints())
	}
	if speaker := deviceNamed(t, api.updated, testSpeakerName); len(speaker.Taints) != 0 {
		t.Errorf("the paired speaker has %+v, want no taint", speaker.Taints)
	}
}

// The slice watch is open in these cases, as in the operator, so a pass
// that changes nothing compares with the watch's copy and sends nothing.
func TestAWatchedSliceKeepsTheTaintsOfDevicesThatAreGone(t *testing.T) {
	cases := map[string]struct {
		speakers func() (map[string]speaker, error)
		gone     string
	}{
		"the output of a card, beside a paired speaker": {
			func() (map[string]speaker, error) { return testSpeakers(), nil }, testSinkName},
		"the last speaker, after it is unpaired": {noSpeakers, testSpeakerName},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gone := []SliceDevice{{Name: c.gone}}
				api := &slicePublishFixture{existing: publishedSlice(gone, 3)}
				operator := radioReconciler(t, api)
				operator.speakers = c.speakers
				runPass(t, operator)
				deviceNamed(t, api.updated, c.gone)
				api.store()
				// The watch decodes only an event whose object has a kind.
				api.existing.APIVersion, api.existing.Kind = "resource.k8s.io/v1", "ResourceSlice"
				api.existing.Metadata.ResourceVersion = "8"

				edited := *api.existing
				edited.Metadata.ResourceVersion = "9"
				edited.Spec.Devices = slices.Clone(edited.Spec.Devices)
				for i := range edited.Spec.Devices {
					edited.Spec.Devices[i].Taints = nil
				}
				event := encode(t, map[string]any{"type": "MODIFIED", "object": edited})
				stream := followAudioSlice(t, operator, api.existing, []string{pause, event, holdOpen})
				api.store()

				for range 10 {
					runPass(t, operator)
				}
				if len(api.requests) != 0 {
					t.Errorf("10 unchanged passes sent %v, want no request", api.requests)
				}

				api.existing = &edited
				stream.release()
				time.Sleep(settleWindow)
				synctest.Wait()
				if repaired := deviceNamed(t, api.updated, c.gone); !reflect.DeepEqual(repaired.Taints, goneTaints()) {
					t.Errorf("after another writer removed the taints, %s has %+v, want %+v", c.gone, repaired.Taints, goneTaints())
				}
			})
		})
	}
}

// A USB card that is the machine's only sound device is unplugged, and
// the machine has no radio. The card's outputs stay as they are, and
// bluetoothd has no part in it.
func TestAPassWithNoRadioLeavesTheOutputsOfAnUnpluggedCardAlone(t *testing.T) {
	api := &slicePublishFixture{existing: publishedSlice(testDevices(), 3)}
	operator := radioReconciler(t, api, "controlC7", "pcmC7D0p")
	operator.speakers = nil

	runPass(t, operator)

	if len(api.requests) != 0 {
		t.Errorf("the pass sent %v, want no request", api.requests)
	}
}

// The kubelet deletes the slice when it starts. An unplugged card
// leaves its device files in the pod, so its output has no taint in the
// slice, and a slice made again from memory would offer an output that
// is not there.
func TestADeletedSliceIsNotMadeAgainForTheOutputsOfAnUnpluggedCard(t *testing.T) {
	cases := map[string][]SliceDevice{
		"the output alone":                   testDevices(),
		"the output and an unpaired speaker": append(testDevices(), SliceDevice{Name: testSpeakerName}),
	}
	for name, devices := range cases {
		t.Run(name, func(t *testing.T) {
			api := &slicePublishFixture{existing: publishedSlice(devices, 3)}
			operator := radioReconciler(t, api, "controlC7", "pcmC7D0p")
			operator.speakers = noSpeakers
			runPass(t, operator)
			api.store()

			api.existing = nil
			runPass(t, operator)

			if api.created != nil {
				t.Errorf("the pass created a slice with %+v, want none", api.created.Spec.Devices)
			}
		})
	}
}

func TestAnUnpairedSpeakerIsTaintedBesideTheOutputOfAnUnpluggedCard(t *testing.T) {
	api := &slicePublishFixture{existing: publishedSlice(append(testDevices(), SliceDevice{Name: testSpeakerName}), 3)}
	operator := radioReconciler(t, api, "controlC7", "pcmC7D0p")
	operator.speakers = noSpeakers

	runPass(t, operator)

	if gone := deviceNamed(t, api.updated, testSpeakerName); !reflect.DeepEqual(gone.Taints, goneTaints()) {
		t.Errorf("the unpaired speaker has %+v, want %+v", gone.Taints, goneTaints())
	}
	if output := deviceNamed(t, api.updated, testSinkName); len(output.Taints) != 0 {
		t.Errorf("the output has %+v, want no taint", output.Taints)
	}
}
