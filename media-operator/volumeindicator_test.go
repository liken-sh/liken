package main

// The wire value "receiver" suppresses the screens' volume bars while
// a provider draws its own. A level from the sinks omits the field.

import (
	"io"
	"testing"
	"testing/synctest"
)

func providerWithOverlay(level float64) volumeDevice {
	device := providerLevel(level)
	device.indicator = relayIndicatorReceiver
	return device
}

func TestTheIndicatorFieldIsSetOnlyForAnExternalOverlay(t *testing.T) {
	cases := []struct {
		name   string
		device volumeDevice
		want   string
	}{
		{name: "a receiver with its own overlay", device: providerWithOverlay(36),
			want: `{"level":0.5,"muted":false,"indicator":"receiver"}`},
		{name: "a receiver the Player draws for", device: providerLevel(36),
			want: `{"level":0.5,"muted":false}`},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			recorder := &volumeWriteRecorder{}
			engine := newVolumeEngine(recorder.write, recorder.publish, io.Discard)

			engine.observe(enginePlayer, []volumeDevice{each.device}, true)

			mustMatchAll(t, recorder.relayed(), []string{each.want})
		})
	}
}

// When the sinks take over the level from the provider, the message has
// no indicator field, so the screens draw the bar again.
func TestALevelFromTheSinksHasNoIndicatorField(t *testing.T) {
	engine, recorder := engineFor(providerWithOverlay(36))
	sink := volumeDevice{kind: deviceSink, name: "front", max: 100, step: 5, level: 40, reported: true}

	engine.observe(enginePlayer, []volumeDevice{sink}, true)

	mustMatchAll(t, recorder.relayed(), []string{`{"level":0.4,"muted":false}`})
}

// A change of the indicator alone republishes the level, so the
// retained message has the current indicator field.
func TestAChangeOfTheIndicatorAloneIsPublished(t *testing.T) {
	engine, recorder := engineFor(providerLevel(36))

	engine.observe(enginePlayer, []volumeDevice{providerWithOverlay(36)}, true)
	engine.observe(enginePlayer, []volumeDevice{providerWithOverlay(36)}, true)
	engine.observe(enginePlayer, []volumeDevice{providerLevel(36)}, true)

	mustMatchAll(t, recorder.relayed(), []string{
		`{"level":0.5,"muted":false,"indicator":"receiver"}`,
		`{"level":0.5,"muted":false}`,
	})
}

func TestAPassSetsTheIndicatorOnlyForReachableExternalVolume(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reachable bool
		want      string
	}{
		{"reachable", true, `{"level":0.5,"muted":false,"indicator":"receiver"}`},
		{"unreachable", false, `{"level":0.4,"muted":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				r.control.Status.Provider.Volume.Reachable = tc.reachable
				r.pass()
				messages := r.messages[theaterVolumeTopic()]
				mustMatch(t, string(messages[len(messages)-1].payload), tc.want)
			})
		})
	}
}
