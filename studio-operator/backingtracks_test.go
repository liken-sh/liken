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
// 18, whose song comes back on the playback channels 15 and 16.
func phoneRoom() studio.Studio {
	s := practiceRoom()
	s.Spec.Sources[0].Channels = append(s.Spec.Sources[0].Channels,
		studio.Channel{Number: 17, Name: "phone-left"}, studio.Channel{Number: 18, Name: "phone-right"})
	s.Spec.Playback = []studio.Playback{{Name: "computer", Mixer: "rack", Channels: []int{15, 16}}}
	s.Spec.BackingTracks = []studio.BackingTrack{{Name: "phone", Channels: []string{"phone-left", "phone-right"}, Playback: "computer"}}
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

func (w *world) expectPlayback(t *testing.T, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, studio.ConditionPlaybackReady, status, reason, words...)
}

const (
	quietPlayback = `computer plays on the channels 15, 16 of the Sink "sink-rack" on the node "node-1"`
	quietTracks   = "phone is on phone-left, phone-right, and can come back on computer"
)

// expectNoWarning checks that both conditions say only what the operator found.
func (w *world) expectNoWarning(t *testing.T) {
	t.Helper()
	for kind, want := range map[string]string{studio.ConditionPlaybackReady: quietPlayback, studio.ConditionBackingTracksReady: quietTracks} {
		if got, _ := conditions.Find(w.api.studio(t, "practice-room").Status.Conditions, kind); got.Message != want || got.Status != conditions.True {
			t.Errorf("%s is %s with %q, want True with %q", kind, got.Status, got.Message, want)
		}
	}
}

func TestAPlaybackHasItsSinkAndABackingTrackItsChannels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		got := w.api.studio(t, "practice-room").Status
		tracks := []studio.BackingTrackStatus{{
			Name: "phone",
			Channels: []studio.BackingChannel{
				{Channel: "phone-left", Source: "rack", Number: 17}, {Channel: "phone-right", Source: "rack", Number: 18},
			},
		}}
		playback := []studio.PlaybackStatus{{
			Name: "computer", Sink: "sink-rack", Node: "node-1", Class: "audio-sink",
			Selector: `device.attributes["audio.liken.sh"].?sink.orValue("") == "sink-rack"`,
			Channels: []int{15, 16},
		}}
		if !reflect.DeepEqual(got.BackingTracks, tracks) || !reflect.DeepEqual(got.Playback, playback) {
			t.Errorf("the status has %+v and %+v, want %+v and %+v", got.BackingTracks, got.Playback, tracks, playback)
		}
		w.expectNoWarning(t)
	})
}

func TestABackingTrackWithNoPlaybackNeedsNoSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		plain := phoneRoom()
		plain.Spec.Playback, plain.Spec.BackingTracks[0].Playback = nil, ""
		w.api.put(studio.StudiosPath, plain)
		w.api.put(slicesPath, slice("node-1", rackCard()))
		w.run(t)
		w.expectTracks(t, conditions.True, reasonBackingTracksFound, "phone is on phone-left, phone-right", "has no playback")
		got := w.api.studio(t, "practice-room").Status
		if _, found := conditions.Find(got.Conditions, studio.ConditionPlaybackReady); found || got.Playback != nil || len(got.BackingTracks[0].Channels) != 2 {
			t.Errorf("the status is %+v, want two channels, no playback and no condition for it", got)
		}
	})
}

// A program can play without any backing track, and with a wiring that has a
// fault.
func TestAPlaybackNeedsNoBackingTrack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		s := phoneRoom()
		s.Spec.BackingTracks = nil
		s.Spec.Groups[0].Members = []string{"cowbell"}
		w.api.put(studio.StudiosPath, s)
		w.run(t)
		w.expectPlayback(t, conditions.True, reasonPlaybackFound, quietPlayback)
	})
}

// The studio stays ready while the Sink is missing, so a recording doesn't
// depend on it. The tracks don't either.
func TestASinkThatLeavesAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		w.api.put(slicesPath, slice("node-1", rackCard()))
		w.waitForIdle()
		w.expectPlayback(t, conditions.False, reasonNoSink, "computer:")
		w.expectTracks(t, conditions.True, reasonBackingTracksFound)
		got := w.api.studio(t, "practice-room").Status
		expectCondition(t, got.Conditions, conditionReady, conditions.True, reasonSourcesReady)
		if held := got.Playback[0]; held.Sink != "" || held.Selector != "" || held.Class != "audio-sink" {
			t.Errorf("the playback is %+v, want the class with no Sink", held)
		}

		w.api.put(slicesPath, slice("node-1", rackCard(), rackSink()))
		w.waitForIdle()
		w.expectPlayback(t, conditions.True, reasonPlaybackFound)
	})
}

func TestAPlaybackThatIsNotReadySaysWhy(t *testing.T) {
	sinks := func(w *world, devices ...resourceapi.Device) {
		w.api.put(slicesPath, slice("node-1", append(devices, rackCard())...))
	}
	change := func(w *world, act func(*studio.Playback)) {
		s := phoneRoom()
		act(&s.Spec.Playback[0])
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
			change(w, func(p *studio.Playback) { p.Class = sourceClass })
			w.api.put(classesPath, deviceClass(sourceClass, `has(device.attributes["audio.liken.sh"].source)`))
		}, conditions.False, reasonNoMatch, []string{"computer:"}},
		{"no Mixer", func(w *world) { change(w, func(p *studio.Playback) { p.Mixer = "desk" }) },
			conditions.False, reasonMixerNotFound, []string{`"desk"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				c.change(w)
				w.run(t)
				w.expectPlayback(t, c.status, c.reason, c.words...)
			})
		})
	}
}

// A program decides by the selector of its own entry, because the condition is
// about all of them.
func TestASinkThatNoClaimCanHaveHasNoSelector(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		tainted := rackSink()
		tainted.Taints = []resourceapi.DeviceTaint{{Key: "audio.liken.sh/no-sink", Effect: resourceapi.DeviceTaintEffectNoSchedule}}
		w.api.put(slicesPath, slice("node-1", rackCard(), tainted))
		w.run(t)
		if got := w.api.studio(t, "practice-room").Status.Playback; len(got) != 1 || got[0].Sink != "sink-rack" || got[0].Selector != "" {
			t.Errorf("the playback is %+v, want the Sink without a selector", got)
		}
	})
}

func TestABackingTrackThatIsNotReadySaysWhy(t *testing.T) {
	cases := []struct {
		name   string
		change func() studio.Studio
		reason string
		words  []string
	}{
		{"a channel that the Studio doesn't have", func() studio.Studio {
			s := phoneRoom()
			s.Spec.BackingTracks[0].Channels = []string{"cowbell", "phone-right"}
			return s
		}, reasonChannelNotFound, []string{`"cowbell"`}},
		{"a channel of another interface", func() studio.Studio {
			s := withDesk(phoneRoom())
			s.Spec.BackingTracks[0].Channels = []string{"synth", "phone-right"}
			return s
		}, reasonChannelsNotOnMixer, []string{`"synth"`, `"desk"`, `"rack"`, `"computer"`}},
		{"a wiring with a fault", func() studio.Studio {
			s := phoneRoom()
			s.Spec.Groups[0].Members = []string{"cowbell"}
			return s
		}, reasonWiringInvalid, []string{"WiringValid"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				w.api.put(studio.StudiosPath, c.change())
				w.run(t)
				w.expectTracks(t, conditions.False, c.reason, c.words...)
			})
		})
	}
}

// The settings are a person's choice, so they are warnings and the condition
// stays True.
func TestTheMessagesWarnAboutTheSettingsOfTheMixer(t *testing.T) {
	playback, tracks := (*world).expectPlayback, (*world).expectTracks
	cases := []struct {
		name    string
		address string
		value   any
		expect  func(*world, *testing.T, conditions.Status, string, ...string)
		reason  string
		words   []string
	}{
		{"an input that listens to its jack", "/ch/15/preamp/rtnsw", 0, playback, reasonPlaybackFound,
			[]string{`input 15 of the Mixer "rack" doesn't take its sound from USB`, "channel 15 of computer"}},
		{"an input that takes another USB channel", "/ch/16/config/rtnsrc", 2, playback, reasonPlaybackFound,
			[]string{`input 16 of the Mixer "rack" takes the USB channel 3`, "channel 16 of computer"}},
		{"an input that is muted", "/ch/15/mix/on", 0, playback, reasonPlaybackFound,
			[]string{`Nobody hears what a program plays on the channel 15 of computer, because the Mixer "rack" mutes input 15, which takes it`}},
		{"a mute that silences the song over USB", "/routing/usb/17/pos", 5, tracks, reasonBackingTracksFound,
			[]string{"the mute of phone-left", "USB"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				w.mixer.Preset(c.address, c.value)
				w.run(t)
				c.expect(w, t, conditions.True, c.reason, c.words...)
			})
		})
	}
}

func TestSettingsThatAreNoWarning(t *testing.T) {
	cases := []struct {
		name   string
		preset map[string]any
	}{
		// Any input can take the channel, so the number needn't be its own.
		{"a playback channel on another input", map[string]any{"/ch/15/preamp/rtnsw": 0, "/ch/09/preamp/rtnsw": 1, "/ch/09/config/rtnsrc": 14}},
		{"one of two inputs is muted", map[string]any{"/ch/15/mix/on": 0, "/ch/09/preamp/rtnsw": 1, "/ch/09/config/rtnsrc": 14}},
		// People then hear the phone itself.
		{"a phone that isn't muted", map[string]any{"/rtn/aux/mix/on": 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newPhoneWorld(t)
				for address, value := range c.preset {
					w.mixer.Preset(address, value)
				}
				w.run(t)
				w.expectNoWarning(t)
			})
		})
	}
}

func TestTheConditionsGoWithTheLastEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newPhoneWorld(t)
		w.run(t)
		w.api.put(studio.StudiosPath, practiceRoom())
		w.waitForIdle()
		got := w.api.studio(t, "practice-room").Status
		_, tracks := conditions.Find(got.Conditions, studio.ConditionBackingTracksReady)
		_, playback := conditions.Find(got.Conditions, studio.ConditionPlaybackReady)
		if tracks || playback || got.BackingTracks != nil || got.Playback != nil {
			t.Errorf("the status is %+v, want nothing about a playback or a track", got)
		}
	})
}
