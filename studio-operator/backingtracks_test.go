package main

import (
	"reflect"
	"testing"
	"testing/synctest"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const sinkClass = "audio-sink"

// sinkDevice is the playback side of a card, with the attributes that
// audio-operator publishes for it.
func sinkDevice(name string, card int64, vendor, product, serial string) resourceapi.Device {
	d := audioDevice(name, map[string]string{"sink": name, "vendor": vendor, "product": product, "serial": serial})
	d.Attributes["card"] = resourceapi.DeviceAttribute{IntValue: &card}
	return d
}

func onCard(d resourceapi.Device, card int64, serial string) resourceapi.Device {
	d.Attributes["card"] = resourceapi.DeviceAttribute{IntValue: &card}
	d.Attributes["serial"] = resourceapi.DeviceAttribute{StringValue: &serial}
	return d
}

func rackCard() resourceapi.Device { return onCard(rackDevice(), 1, "A1") }

func rackSink() resourceapi.Device { return sinkDevice("sink-rack", 1, "1397", "00d4", "A1") }

// phoneRoom returns the practice room with the phone on channels 17 and
// 18, which the song comes back on channels 15 and 16.
func phoneRoom() studio.Studio {
	s := practiceRoom()
	s.Spec.Sources[0].Channels = append(s.Spec.Sources[0].Channels,
		studio.Channel{Number: 17, Name: "phone-left"}, studio.Channel{Number: 18, Name: "phone-right"})
	s.Spec.BackingTracks = []studio.BackingTrack{{
		Name: "phone", Channels: []string{"phone-left", "phone-right"},
		Returns: &studio.BackingReturns{Mixer: "rack", Channels: []int{15, 16}},
	}}
	return s
}

// newPhoneWorld has an XR18 whose aux input carries the phone, muted, and
// whose inputs 15 and 16 take the USB channels 15 and 16.
func newPhoneWorld(t *testing.T) *world {
	w := newWorld(t)
	w.api.put(classesPath, deviceClass(sinkClass, `device.driver == "audio.liken.sh" && has(device.attributes["audio.liken.sh"].sink)`))
	w.api.put(slicesPath, slice("node-1", rackCard(), rackSink()))
	w.mixer.Preset("/routing/usb/17/src", 16)
	w.mixer.Preset("/routing/usb/18/src", 17)
	w.mixer.Preset("/rtn/aux/mix/on", 0)
	w.mixer.Preset("/ch/15/preamp/rtnsw", 1)
	w.mixer.Preset("/ch/16/preamp/rtnsw", 1)
	w.api.put(studio.MixersPath, rackMixer())
	w.api.put(studio.StudiosPath, phoneRoom())
	return w
}

func (w *world) expectTracks(t *testing.T, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, studio.ConditionBackingTracksReady, status, reason, words...)
}

func (w *world) message(t *testing.T) string {
	t.Helper()
	got, _ := conditions.Find(w.api.studio(t, "practice-room").Status.Conditions, studio.ConditionBackingTracksReady)
	return got.Message
}

func TestABackingTrackHasItsChannelsAndItsSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		w.expectTracks(t, conditions.True, reasonBackingTracksFound, "phone", "sink-rack", "15, 16")
		got := w.api.studio(t, "practice-room").Status.BackingTracks
		want := []studio.BackingTrackStatus{{
			Name: "phone",
			Channels: []studio.BackingChannel{
				{Channel: "phone-left", Source: "rack", Number: 17}, {Channel: "phone-right", Source: "rack", Number: 18},
			},
			Returns: &studio.BackingReturnsStatus{
				Sink: "sink-rack", Node: "node-1", Class: "audio-sink",
				Selector: `device.attributes["audio.liken.sh"].?sink.orValue("") == "sink-rack"`,
				Channels: []int{15, 16},
			},
		}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the tracks are %+v, want %+v", got, want)
		}
		if message := w.message(t); message != `phone comes back on the channels 15, 16 of the Sink "sink-rack" on the node "node-1"` {
			t.Errorf("the message is %q, want no warning", message)
		}
	})
}

func TestABackingTrackWithNoReturnNeedsNoSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		plain := phoneRoom()
		plain.Spec.BackingTracks[0].Returns = nil
		w.api.put(studio.StudiosPath, plain)
		w.api.put(slicesPath, slice("node-1", rackCard()))
		w.mixer.Preset("/rtn/aux/mix/on", 1)
		w.run(t)
		w.expectTracks(t, conditions.True, reasonBackingTracksFound, "phone has no return")
		if got := w.api.studio(t, "practice-room").Status.BackingTracks[0]; got.Returns != nil || len(got.Channels) != 2 {
			t.Errorf("the track is %+v, want two channels and no returns", got)
		}
	})
}

func TestABackingTrackThatOnlyAProgramPlaysNeedsNoChannels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		layers := phoneRoom()
		layers.Spec.BackingTracks[0].Name, layers.Spec.BackingTracks[0].Channels = "layers", nil
		w.api.put(studio.StudiosPath, layers)
		w.run(t)
		if message, want := w.message(t), `layers can play on the channels 15, 16 of the Sink "sink-rack" on the node "node-1"`; message != want {
			t.Errorf("the message is %q, want %q", message, want)
		}
		if got := w.api.studio(t, "practice-room").Status.BackingTracks[0]; got.Channels != nil || got.Returns.Sink != "sink-rack" {
			t.Errorf("the track is %+v, want a Sink and no channels", got)
		}
	})
}

// The studio stays ready while the return is missing, so a recording
// doesn't depend on it.
func TestASinkThatLeavesAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		w.api.put(slicesPath, slice("node-1", rackCard()))
		w.waitForIdle()
		w.expectTracks(t, conditions.False, reasonNoSink, "phone:")
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
		returns := w.api.studio(t, "practice-room").Status.BackingTracks[0].Returns
		if returns.Sink != "" || returns.Selector != "" || returns.Class != "audio-sink" {
			t.Errorf("the returns are %+v, want the class with no Sink", returns)
		}

		w.api.put(slicesPath, slice("node-1", rackCard(), rackSink()))
		w.waitForIdle()
		w.expectTracks(t, conditions.True, reasonBackingTracksFound)
	})
}

func TestABackingTrackThatIsNotReadySaysWhy(t *testing.T) {
	sinks := func(w *world, devices ...resourceapi.Device) {
		w.api.put(slicesPath, slice("node-1", append(devices, rackCard())...))
	}
	change := func(w *world, act func(track *studio.BackingTrack)) {
		s := phoneRoom()
		act(&s.Spec.BackingTracks[0])
		w.api.put(studio.StudiosPath, s)
	}
	cases := []struct {
		name   string
		change func(w *world)
		status conditions.Status
		reason string
		words  []string
	}{
		{"two sinks of the card", func(w *world) { sinks(w, rackSink(), sinkDevice("sink-rack-2", 1, "1397", "00d4", "A1")) },
			conditions.False, reasonSeveralSinks, []string{"sink-rack", "sink-rack-2"}},
		{"a sink of another card", func(w *world) { sinks(w, sinkDevice("sink-hdmi", 2, "1397", "00d4", "A1")) },
			conditions.False, reasonNoSink, []string{`"rack-usb"`}},
		{"a sink with another serial", func(w *world) { sinks(w, sinkDevice("sink-twin", 1, "1397", "00d4", "B2")) },
			conditions.False, reasonNoSink, nil},
		{"a sink on another node", func(w *world) {
			sinks(w)
			other := slice("node-2", rackSink())
			w.api.put(slicesPath, other)
		}, conditions.False, reasonNoSink, nil},
		{"a source with no card", func(w *world) { w.api.put(slicesPath, slice("node-1", rackDevice(), rackSink())) },
			conditions.False, reasonNoSink, nil},
		{"a sink that no claim can use", func(w *world) {
			tainted := rackSink()
			tainted.Taints = []resourceapi.DeviceTaint{{Key: "audio.liken.sh/no-sink", Effect: resourceapi.DeviceTaintEffectNoSchedule}}
			sinks(w, tainted)
		}, conditions.False, reasonSinkNotReady, []string{"audio.liken.sh/no-sink"}},
		{"a pool that isn't complete", func(w *world) {
			partial := slice("node-1", rackCard())
			partial.Spec.Pool.ResourceSliceCount = 2
			w.api.put(slicesPath, partial)
		}, conditions.Unknown, reasonPoolIncomplete, []string{"audio.liken.sh"}},
		{"no class", func(w *world) { w.api.remove(classesPath, sinkClass) },
			conditions.False, reasonDeviceClassNotFound, []string{`"audio-sink"`}},
		{"a class that excludes the sink", func(w *world) {
			change(w, func(track *studio.BackingTrack) { track.Returns.Class = sourceClass })
			w.api.put(classesPath, deviceClass(sourceClass, `has(device.attributes["audio.liken.sh"].source)`))
		}, conditions.False, reasonNoMatch, []string{"phone:"}},
		{"no Mixer", func(w *world) {
			change(w, func(track *studio.BackingTrack) { track.Returns.Mixer = "desk" })
		}, conditions.False, reasonMixerNotFound, []string{`"desk"`}},
		{"a channel that the Studio doesn't have", func(w *world) {
			change(w, func(track *studio.BackingTrack) { track.Channels = []string{"cowbell", "phone-right"} })
		}, conditions.False, reasonChannelNotFound, []string{`"cowbell"`}},
		{"a channel of another interface", func(w *world) {
			s := withDesk(phoneRoom())
			s.Spec.BackingTracks[0].Channels = []string{"synth", "phone-right"}
			w.api.put(studio.StudiosPath, s)
		}, conditions.False, reasonChannelsNotOnMixer, []string{`"synth"`, `"desk"`, `"rack"`}},
		{"a wiring with a fault", func(w *world) {
			s := phoneRoom()
			s.Spec.Groups[0].Members = []string{"cowbell"}
			w.api.put(studio.StudiosPath, s)
		}, conditions.False, reasonWiringInvalid, []string{"WiringValid"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				c.change(w)
				w.run(t)
				w.expectTracks(t, c.status, c.reason, c.words...)
			})
		})
	}
}

// Both settings are a person's choice, so they are warnings and the
// condition stays True.
func TestTheMessageWarnsAboutTheSettingsOfTheMixer(t *testing.T) {
	cases := []struct {
		name    string
		address string
		value   any
		words   []string
	}{
		{"a return that listens to its jack", "/ch/15/preamp/rtnsw", 0,
			[]string{`input 15 of the Mixer "rack" doesn't take its sound from USB`, "channel 15"}},
		{"a return that takes another USB channel", "/ch/16/config/rtnsrc", 2,
			[]string{`input 16 of the Mixer "rack" takes the USB channel 3`, "channel 16"}},
		{"a song that isn't muted", "/rtn/aux/mix/on", 1,
			[]string{"phone-left, phone-right", "twice"}},
		{"a mute that silences the song over USB", "/routing/usb/17/pos", 5,
			[]string{"the mute of phone-left", "USB"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				w.mixer.Preset(c.address, c.value)
				w.run(t)
				w.expectTracks(t, conditions.True, reasonBackingTracksFound, c.words...)
			})
		})
	}
}

// A return on any input of the mixer is heard, so the number needn't be
// the input's own.
func TestAReturnOnAnotherInputIsNoWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.mixer.Preset("/ch/15/preamp/rtnsw", 0)
		w.mixer.Preset("/ch/09/preamp/rtnsw", 1)
		w.mixer.Preset("/ch/09/config/rtnsrc", 14)
		w.run(t)
		if message := w.message(t); message != `phone comes back on the channels 15, 16 of the Sink "sink-rack" on the node "node-1"` {
			t.Errorf("the message is %q, want no warning", message)
		}
	})
}

func TestTheConditionGoesWithTheLastBackingTrack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		w.api.put(studio.StudiosPath, practiceRoom())
		w.waitForIdle()
		got := w.api.studio(t, "practice-room").Status
		if _, found := conditions.Find(got.Conditions, studio.ConditionBackingTracksReady); found || got.BackingTracks != nil {
			t.Errorf("the status is %+v, want no backing tracks and no condition", got)
		}
	})
}
