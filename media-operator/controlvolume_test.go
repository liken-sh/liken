package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestControlVolumePacesAndClampsHeldStepsAndSettlesToReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		volume := r.control.Status.Provider.Volume
		volume.Level = -59
		r.pass()
		press(r.media, "KEY_VOLUMEDOWN", 1)
		synctest.Wait()
		r.pass()
		first := r.control.Status.Player.VolumeAsk
		mustMatch(t, first.Level, -59.5)
		press(r.media, "KEY_VOLUMEDOWN", 2)
		press(r.media, "KEY_VOLUMEDOWN", 2)
		time.Sleep(99 * time.Millisecond)
		r.pass()
		mustMatch(t, *r.control.Status.Player.VolumeAsk, *first)
		time.Sleep(time.Millisecond)
		// The engine's timer fires at this same instant.
		synctest.Wait()
		r.pass()
		second := r.control.Status.Player.VolumeAsk
		mustMatch(t, second.Level, -60)
		mustMatch(t, second.ID > first.ID, true)
		volume.Level = -49
		r.pass()
		time.Sleep(time.Second)
		press(r.media, "KEY_MUTE", 1)
		press(r.media, "KEY_MUTE", 2)
		synctest.Wait()
		r.pass()
		third := r.control.Status.Player.VolumeAsk
		mustMatch(t, third.Level, -49)
		mustMatch(t, third.Mute, true)
		mustMatch(t, third.ID > second.ID, true)
	})
}
func TestControlScaleChangeDropsAnUnsentTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		press(r.media, "KEY_VOLUMEUP", 2)
		r.control.Status.Provider.Volume.Step = 2
		r.pass()
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
		r.media.commandVolume("house", "theater", []byte(`{"step":"down"}`))
		synctest.Wait()
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk.Level, -32)
	})
}
func TestControlFallbackRequiresALiveReportAndDecodedAudio(t *testing.T) {
	cases := []struct {
		name   string
		change func(*controlledRoom)
		sinks  int
	}{
		{"omitted", func(r *controlledRoom) { r.control.Status.Provider.Volume = nil }, 1},
		{"decoded", func(r *controlledRoom) {
			r.control.Status.Provider.Volume = nil
			r.cluster.pods["movie-playback"] = housePlaybackPod()
		}, 1},
		{"unreachable", func(r *controlledRoom) { r.control.Status.Provider.Volume = &ProviderVolume{} }, 1},
		{"invalid limits", func(r *controlledRoom) { r.control.Status.Provider.Volume.Min = 1 }, 0},
		{"invalid step", func(r *controlledRoom) { r.control.Status.Provider.Volume.Step = 0 }, 0},
		{"stale session", func(r *controlledRoom) { r.control.Status.Provider.Session = "older" }, 0},
		{"missing report", func(r *controlledRoom) { r.control.Status.Provider = nil }, 0},
		{"encoded", func(r *controlledRoom) {
			r.control.Status.Provider.Volume = nil
			pod := housePlaybackPod()
			pod.Spec.Containers[0].Env = append(pod.Spec.Containers[0].Env, EnvVar{Name: playerOptionsVariable, Value: "--audio-spdif=ac3"})
			r.cluster.pods["movie-playback"] = pod
		}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				c.change(r)
				r.pass(runningPlays()...)
				press(r.media, "KEY_VOLUMEUP", 1)
				synctest.Wait()
				r.pass(runningPlays()...)
				mustMatch(t, len(r.cluster.sinkCommands), c.sinks)
				mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
			})
		})
	}
}
func TestControlPassthroughNeedsFreshExternalVolumeAndTheSameSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.player().Spec.Passthrough = passthroughOn
		r.cluster.sinks["front"].Status.Passthrough = []string{"AC3"}
		codecs := func() []string { return r.media.passthroughFor(r.player()).codecs }
		mustMatchAll(t, codecs(), nil)
		r.connect()
		mustMatchAll(t, codecs(), []string{"ac3"})
		r.control.Status.Provider.Volume.Reachable = false
		mustMatchAll(t, codecs(), nil)
		r.control.Status.Provider.Volume.Reachable = true
		r.player().Spec.Sinks[0].Selector = "false"
		mustMatchAll(t, codecs(), nil)
		r.pass()
		mustMatchAll(t, r.control.Status.Player.Sinks, nil)
		mustMatchAll(t, r.player().Status.Sinks, nil)
		r.player().Spec.Control = &ControlChoice{Mode: "Local"}
		mustMatchAll(t, codecs(), nil)
	})
}

func TestRemovingExternalControlDuringPassthroughKeepsTheSinksQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := passthroughRoom(t)
		r.cluster.plays["movie"] = housePlay("https://nas/film.mkv")
		r.media.pass()
		synctest.Wait()
		r.player().Spec.Control = nil
		r.player().Metadata.Generation++
		r.pass(runningPlays()...)
		r.media.commandVolume("house", "theater", []byte(`{"step":"up"}`))
		synctest.Wait()
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, len(r.cluster.sinkCommands), 0)
		messages := r.messages[theaterVolumeTopic()]
		mustMatch(t, string(messages[len(messages)-1].payload), `{"available":false,"level":0.5,"muted":false,"indicator":"receiver"}`)

		r.pass()
		r.media.commandVolume("house", "theater", []byte(`{"step":"up"}`))
		synctest.Wait()
		mustMatch(t, len(r.cluster.sinkCommands), 1)
	})
}

func TestControlUsesTheProvidersPrecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		r.control.Status.Provider.Volume = &ProviderVolume{Reachable: true, Min: 0, Max: 1, Level: 0, Step: 0.0001}
		r.pass()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.pass()
		mustMatch(t, requestedLevel(t, r.control.Status.Player), 0.0001)
	})
}

func TestControlRechecksTheBindingBeforeLaunchingAnEncodedPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.player().Spec.Passthrough = passthroughOn
		r.cluster.sinks["front"].Status.Passthrough = []string{"AC3"}
		r.connect()
		r.cluster.slices[0].Spec.NodeName = "other"
		r.media.screenCache = nil
		mustMatchAll(t, r.media.passthroughFor(r.player()).codecs, nil)
	})
}

func requestedLevel(t *testing.T, report *PlayerReport) float64 {
	t.Helper()
	if report.VolumeAsk == nil {
		t.Fatal("the provider received no volume request")
	}
	return report.VolumeAsk.Level
}
