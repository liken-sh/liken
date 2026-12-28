package main

import (
	"context"
	"net"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestAMixerReportsWhatItRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)

		got := w.api.mixer(t, "rack").Status
		expectCondition(t, got.Conditions, conditionReachable, conditions.True, reasonAnswers, mixerAddress)
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourceSelected, "XR18", `"rack-usb"`, `"node-1"`)
		if got.Model != "XR18" || got.Firmware != "1.17" || got.Address != mixerAddress {
			t.Errorf("the status is %+v, want an XR18 with firmware 1.17 at %s", got, mixerAddress)
		}
		no := false
		want := studio.MixerInput{Number: 1, Name: "Kick In", Muted: &no, Preamp: &studio.Preamp{Number: 1, GainDecibels: "6", PhantomPower: &no}}
		if len(got.Inputs) != 16 || !reflect.DeepEqual(got.Inputs[0], want) {
			t.Errorf("the inputs are %+v, want 16 that start with Kick In, unmuted, on a preamp at 6 dB", got.Inputs)
		}
		if want := (studio.USBChannel{Channel: 1, Signal: "Ch01", Input: 1, Tap: "PREEQ"}); len(got.Behringer.USB) != 18 || got.Behringer.USB[0] != want {
			t.Errorf("the USB routing is %+v, want 18 channels that start with %+v", got.Behringer.USB, want)
		}
	})
}

func TestAMuteOnTheMixerReachesItsStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		w.mixer.Set("/ch/02/mix/on", 0)
		w.waitForIdle()
		if got := w.api.mixer(t, "rack").Status.Inputs[1]; !*got.Muted {
			t.Errorf("input 2 is %+v, want it muted", got)
		}
	})
}

// somebodyMutes writes commands into the status of the rack, as a screen does,
// and a result as if the operator had sent the first one.
func somebodyMutes(m *studio.Mixer) {
	asked := time.Date(2026, 12, 28, 20, 14, 3, 0, time.UTC)
	m.Status.Commands = &studio.MixerCommands{Mute: map[string]studio.MuteCommand{
		"9": {ID: "7f0c", At: asked, Muted: true}, studio.AuxInputKey: {ID: "81d2", At: asked},
	}}
	m.Status.Results = &studio.MixerResults{Mute: map[string]studio.CommandResult{
		"9": {ID: "7f0c", Result: studio.ResultConfirmed}, studio.AuxInputKey: {ID: "81d2", Result: studio.ResultFailed, Reason: studio.ReasonExpired},
	}}
}

// The status belongs to the operator, except the commands. A pass that
// dropped them would lose the press of a key.
func TestAStatusWriteKeepsTheCommandsAndTheResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		want := rackMixer()
		somebodyMutes(&want)
		w.api.put(studio.MixersPath, want)
		w.run(t)
		w.mixer.Set("/ch/02/mix/on", 0)
		w.waitForIdle()
		got := w.api.mixer(t, "rack").Status
		if !*got.Inputs[1].Muted || !reflect.DeepEqual(got.Commands, want.Status.Commands) || !reflect.DeepEqual(got.Results, want.Status.Results) {
			t.Errorf("the commands are %+v and the results %+v, want them unchanged", got.Commands, got.Results)
		}
	})
}

func TestANewNameOnTheMixerReachesTheStudio(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		w.mixer.Set("/ch/02/config/name", "Snare Top")
		synctest.Wait()
		if got := w.api.mixer(t, "rack").Status.Inputs[1].Name; got != "Snare Top" {
			t.Errorf("the Mixer has the name %q, want Snare Top", got)
		}
		if got := w.api.studio(t, "practice-room").Status.Sources[0].Channels[1].MixerName; got != "Snare Top" {
			t.Errorf("the Studio has the name %q, want Snare Top", got)
		}
	})
}

// While nothing changes, the operator writes nothing, although it sends
// queries to the mixer the whole time.
func TestAnIdleOperatorWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		before := w.api.writeCount()
		time.Sleep(time.Hour)
		synctest.Wait()
		if after := w.api.writeCount(); after != before {
			t.Errorf("the operator wrote %d statuses in an idle hour, want none", after-before)
		}
	})
}

func TestADeletedMixerClosesItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		if got := w.mixer.Open(); got != 1 {
			t.Fatalf("%d connections are open, want 1", got)
		}
		w.api.remove(studio.MixersPath, "rack")
		w.waitForIdle()
		if got := w.mixer.Open(); got != 0 {
			t.Errorf("%d connections are open after the delete, want 0", got)
		}
		sent := len(w.mixer.Received())
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := len(w.mixer.Received()); got != sent {
			t.Errorf("the operator sent %d packets after the delete, want none", got-sent)
		}
	})
}

// The status keeps nothing of the mixer at the old address, and the
// operator leaves that mixer alone.
func TestANewAddressConnectsToTheNewMixerOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		second := behringertest.New(t)
		second.Off()
		w.network.Connect("other.example.com:10024", second)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)

		moved := rackMixer()
		moved.Spec.Behringer.Address = "other.example.com"
		w.api.put(studio.MixersPath, moved)
		w.waitForIdle()
		got := w.api.mixer(t, "rack").Status
		if got.Model != "" || got.Inputs != nil || got.Behringer != nil || got.Address != "other.example.com" {
			t.Errorf("the status is %+v, want no reading and the new address", got)
		}
		expectCondition(t, got.Conditions, conditionReachable, conditions.Unknown, reasonConnecting)
		expectCondition(t, got.Conditions, conditionReady, conditions.Unknown, reasonModelUnknown, `"rack-usb"`)
		if first, now := w.mixer.Open(), second.Open(); first != 0 || now != 1 {
			t.Errorf("%d connections are open to the old address and %d to the new one, want 0 and 1", first, now)
		}
	})
}

// slowClose is a connection that takes a second to close.
type slowClose struct{ net.Conn }

func (c slowClose) Close() error {
	time.Sleep(time.Second)
	return c.Conn.Close()
}

// Someone deletes a Mixer and creates it again with the same name while
// a watch is down. The operator sees an update with another UID, and the
// mixer never has two connections.
func TestAMixerCreatedAgainGetsANewConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, network := behringertest.New(t), &behringertest.Network{}
		network.Connect(mixerAddress+":10024", fake)
		units := newMixerUnits(func(ctx context.Context, kind, address string) (net.Conn, error) {
			if open := fake.Open(); open != 0 {
				t.Errorf("%d connections are open while the operator opens another, want 0", open)
			}
			conn, err := network.Dial(ctx, kind, address)
			return slowClose{conn}, err
		}, func() {})
		defer units.stopAll()
		first := rackMixer()
		first.Metadata.UID = "first"
		units.follow(t.Context(), []studio.Mixer{first}, connectionOwners([]studio.Mixer{first}))
		synctest.Wait()
		second := first
		second.Metadata.UID = "second"
		units.follow(t.Context(), []studio.Mixer{second}, connectionOwners([]studio.Mixer{second}))
		synctest.Wait()
		if dials, open := fake.Dials(), fake.Open(); dials != 2 || open != 1 {
			t.Errorf("there were %d connections and %d are open, want 2 and 1", dials, open)
		}
	})
}

// A new operator process starts while the mixer is off. It keeps what
// the last process read, and the Reachable condition until it knows
// better.
func TestARestartKeepsTheLastReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Off()
		held := rackMixer()
		held.Status = studio.MixerStatus{
			Address: mixerAddress, Model: "XR18", Firmware: "1.17", Inputs: []studio.MixerInput{{Number: 1, Name: "Kick In"}},
			Behringer:  &studio.BehringerStatus{},
			Conditions: []conditions.Condition{{Type: conditionReachable, Status: conditions.True, Reason: reasonAnswers, Message: "The mixer answers at " + mixerAddress}},
		}
		w.api.put(studio.MixersPath, held)
		w.run(t)
		got := w.api.mixer(t, "rack").Status
		if got.Model != "XR18" || len(got.Inputs) != 1 {
			t.Errorf("the status is %+v, want the last reading", got)
		}
		expectCondition(t, got.Conditions, conditionReachable, conditions.True, reasonAnswers)

		time.Sleep(time.Minute)
		synctest.Wait()
		got = w.api.mixer(t, "rack").Status
		expectCondition(t, got.Conditions, conditionReachable, conditions.False, reasonUnreachable)
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourceSelected)
		if len(got.Inputs) != 1 {
			t.Errorf("the inputs are %+v, want the last reading", got.Inputs)
		}
	})
}

func TestAMixerThatRestartsIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		w.mixer.Off()
		time.Sleep(5 * time.Minute)
		w.mixer.Identify("XR18", "1.18")
		w.mixer.Preset("/ch/01/config/name", "Vocal")
		w.mixer.On()
		time.Sleep(2 * time.Minute)
		synctest.Wait()

		got := w.api.mixer(t, "rack").Status
		expectCondition(t, got.Conditions, conditionReachable, conditions.True, reasonAnswers)
		if got.Firmware != "1.18" || got.Inputs[0].Name != "Vocal" {
			t.Errorf("the status is %+v, want the firmware and the name from after the restart", got)
		}
		var reasons []string
		for _, event := range w.api.recorded.About(studio.MixerKind, "rack") {
			reasons = append(reasons, event.Type+" "+event.Reason)
		}
		if !slices.Contains(reasons, "Warning "+reasonUnreachable) || !slices.Contains(reasons, "Normal "+reasonAnswers) {
			t.Errorf("the Events are %v, want one for each change of Reachable", reasons)
		}
	})
}

func TestAMixerThatTheOperatorCannotReadIsNotReady(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(m *behringertest.Mixer)
		reason  string
		words   []string
	}{
		{"another model", func(m *behringertest.Mixer) { m.Identify("X32", "4.06") }, reasonModelUnsupported, []string{`"X32"`}},
		{"no model", func(m *behringertest.Mixer) { m.IdentifyAs("192.0.2.10") }, reasonSettingsUnread, []string{"/xinfo came with 1 strings"}},
		{"a setting that doesn't parse", func(m *behringertest.Mixer) { m.Preset("/routing/usb/03/src", 99) }, reasonSettingsUnread, []string{"/routing/usb/03/src came with the value 99"}},
		{"many settings that aren't answered", func(m *behringertest.Mixer) {
			for _, input := range []string{"01", "02", "03", "04", "05", "06"} {
				m.Drop("/ch/"+input+"/config/name", 100)
			}
		}, reasonSettingsUnread, []string{"/ch/01/config/name wasn't answered", "and 2 more"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.prepare(w.mixer)
				w.api.put(studio.MixersPath, rackMixer())
				w.api.put(studio.StudiosPath, practiceRoom())
				w.run(t)
				time.Sleep(20 * time.Second)
				synctest.Wait()
				got := w.api.mixer(t, "rack").Status
				expectCondition(t, got.Conditions, conditionReachable, conditions.True, reasonAnswers)
				expectCondition(t, got.Conditions, conditionReady, conditions.False, c.reason, c.words...)
				expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
			})
		})
	}
}

// A newer release's CRD can have a driver block that this release drops
// when it decodes the spec.
func TestAMixerWithNoKnownDriverHasNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		unknown := rackMixer()
		unknown.Spec.Behringer = nil
		w.api.put(studio.MixersPath, unknown)
		w.run(t)
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReachable, conditions.Unknown, reasonNoDriver)
		if got := w.mixer.Dials(); got != 0 {
			t.Errorf("the operator opened %d connections, want none", got)
		}
	})
}

// A write that the API server refuses is tried again, although no watch
// event follows it.
func TestARefusedStatusWriteIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.refusals = 50 })
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		if got := w.api.writeCount(); got != 0 {
			t.Fatalf("the API server accepted %d writes, want none yet", got)
		}
		w.api.change(func(a *fakeAPI) { a.refusals = 0 })
		time.Sleep(retryDelay)
		synctest.Wait()
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReachable, conditions.True, reasonAnswers)
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
	})
}

func TestAnAddressThatDoesNotResolveIsUnreachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		misspelled := rackMixer()
		misspelled.Spec.Behringer.Address = "mixre.example.com"
		w.api.put(studio.MixersPath, misspelled)
		w.run(t)
		got := w.api.mixer(t, "rack").Status
		expectCondition(t, got.Conditions, conditionReachable, conditions.False, reasonUnreachable, `no address found for the host "mixre.example.com"`)
	})
}

// A pass's write of the status meets a conflict, because someone changed
// the address while the write was on its way. The second try composes
// the status for the new address, and the driver that ran in that pass
// has read the old one.
func TestAnAddressThatChangesDuringAWriteGetsNoOldReadings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		second := behringertest.New(t)
		second.Off()
		w.network.Connect("other.example.com:10024", second)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		w.api.change(func(a *fakeAPI) { a.statusDelay = 2 * time.Second })
		w.mixer.Set("/ch/02/config/name", "Snare")
		time.Sleep(time.Second)
		moved := rackMixer()
		moved.Spec.Behringer.Address = "other.example.com"
		w.api.put(studio.MixersPath, moved)
		time.Sleep(time.Hour)
		synctest.Wait()
		got := w.api.mixer(t, "rack").Status
		if got.Address != "other.example.com" || got.Model != "" || got.Inputs != nil {
			t.Errorf("the status has the address %s, the model %q, and %d inputs, want the new address and no reading", got.Address, got.Model, len(got.Inputs))
		}
	})
}

// heldFault is a Mixer that the last operator process couldn't read.
func heldFault(model, reason string) studio.Mixer {
	held := rackMixer()
	held.Status = studio.MixerStatus{
		Address: mixerAddress, Model: model, Firmware: "4.06",
		Conditions: []conditions.Condition{
			{Type: conditionReachable, Status: conditions.True, Reason: reasonAnswers, Message: "The mixer answers"},
			{Type: conditionReady, Status: conditions.False, Reason: reason, Message: "from the last process"},
		},
	}
	return held
}

func TestARestartKeepsAFaultUntilTheMixerAnswers(t *testing.T) {
	cases := []struct {
		name, model, reason string
		fault               func(m *behringertest.Mixer)
	}{
		{"another model", "X32", reasonModelUnsupported, func(m *behringertest.Mixer) { m.Identify("X32", "4.06") }},
		{"unread settings", "XR18", reasonSettingsUnread, func(m *behringertest.Mixer) { m.Preset("/routing/usb/03/src", 99) }},
		{"no identity", "", reasonSettingsUnread, func(m *behringertest.Mixer) { m.IdentifyAs("192.0.2.10") }},
	}
	for _, c := range cases {
		t.Run(c.name+" while the mixer is off", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.mixer.Off()
				w.api.put(studio.MixersPath, heldFault(c.model, c.reason))
				w.run(t)
				time.Sleep(time.Hour)
				synctest.Wait()
				expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.False, c.reason)
			})
		})
		t.Run(c.name+" while the mixer is on", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.fault(w.mixer)
				w.api.put(studio.MixersPath, heldFault(c.model, c.reason))
				w.run(t)
				time.Sleep(time.Minute)
				synctest.Wait()
				if events := w.api.recorded.About(studio.MixerKind, "rack"); len(events) != 0 {
					t.Errorf("a rollout posted %+v, want no Events", events)
				}
			})
		})
	}
}

// The model alone shows that the driver can't read the mixer, after a
// missing Source replaced the reason in the condition.
func TestARestartKnowsAnUnsupportedModelFromTheStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Off()
		w.api.put(studio.MixersPath, heldFault("X32", reasonNoMatch))
		w.run(t)
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.False, reasonModelUnsupported, `"X32"`)
	})
}

// The older Mixer has the connection, although its name sorts second.
// The younger one gets it when the older one is gone.
func TestTwoMixersWithOneAddressShareNoConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Kick In")
		w.api.put(studio.MixersPath, rackMixer())
		time.Sleep(time.Minute)
		younger := rackMixer()
		younger.Metadata.Name = "copy"
		younger.Spec.Behringer.Address = "Mixer.Example.com:10024"
		w.api.put(studio.MixersPath, younger)
		w.run(t)
		time.Sleep(time.Hour)
		synctest.Wait()

		if dials := w.mixer.Dials(); dials != 1 {
			t.Errorf("the operator opened %d connections to one mixer, want 1", dials)
		}
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.True, reasonSourceSelected)
		got := w.api.mixer(t, "copy").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.False, reasonAddressInUse, `"rack"`)
		expectCondition(t, got.Conditions, conditionReachable, conditions.Unknown, reasonAddressInUse, `"rack"`)
		if got.Source.Source != "rack-usb" || got.Model != "" {
			t.Errorf("the status is %+v, want the Source and no reading", got)
		}

		w.api.remove(studio.MixersPath, "rack")
		w.waitForIdle()
		got = w.api.mixer(t, "copy").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourceSelected)
		expectCondition(t, got.Conditions, conditionReachable, conditions.True, reasonAnswers)
		if open := w.mixer.Open(); open != 1 {
			t.Errorf("%d connections are open, want 1", open)
		}
	})
}

func TestMixersOfOneAgeAreOrderedByName(t *testing.T) {
	first, second := rackMixer(), rackMixer()
	second.Metadata.Name = "shelf"
	for _, mixers := range [][]studio.Mixer{{first, second}, {second, first}} {
		if got := connectionOwners(mixers).owner(first.Spec); got != "rack" {
			t.Errorf("the owner is %q, want rack in any order", got)
		}
	}
}

// Latin-1 text isn't valid UTF-8, and JSON can't carry it. Without a
// conversion, the status that comes back never equals the one that the
// operator composes, and each pass writes again.
func TestANameThatIsNotUTF8IsWrittenOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Preset("/ch/01/config/name", "Caf\xe9")
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		before := w.api.writeCount()
		w.api.put(classesPath, deviceClass(sourceClass, `device.driver == "audio.liken.sh"`))
		w.waitForIdle()
		if writes := w.api.writeCount() - before; writes != 0 {
			t.Errorf("a pass with nothing new wrote %d statuses, want none", writes)
		}
		if got := w.api.mixer(t, "rack").Status.Inputs[0].Name; got != "Caf\uFFFD" {
			t.Errorf("the name is %q, want the replacement character in place of the bad byte", got)
		}
	})
}

// A Mixer that gets the connection while the mixer is off no longer has
// the reason that names the deleted one.
func TestTheNextOwnerOfAnAddressForgetsTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.mixer.Off()
		w.api.put(studio.MixersPath, rackMixer())
		time.Sleep(time.Minute)
		younger := rackMixer()
		younger.Metadata.Name = "copy"
		w.api.put(studio.MixersPath, younger)
		w.run(t)
		w.api.remove(studio.MixersPath, "rack")
		w.waitForIdle()
		got := w.api.mixer(t, "copy").Status
		expectCondition(t, got.Conditions, conditionReachable, conditions.Unknown, reasonConnecting)
		expectCondition(t, got.Conditions, conditionReady, conditions.Unknown, reasonModelUnknown)
	})
}
