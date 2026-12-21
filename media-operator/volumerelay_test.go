package main

// These tests run the volume engine inside the operator, against the
// fake API server of operate_test.go and the fake broker of bus_test.go.

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"
)

// frontSink is the house Player's Sink, at a volume of 40.
func frontSink() *Sink {
	level := 40
	return &Sink{Metadata: ObjectMeta{Name: "front"}, Status: SinkStatus{Observed: SinkObserved{Volume: &level}}}
}

func volumeCluster() *fakeCluster {
	cluster := screenCluster()
	cluster.sinks["front"] = frontSink()
	cluster.players["theater"].Status.Sinks = []PlayerSinkStatus{{Request: "audio0", Name: "front"}}
	return cluster
}

func houseSinks() []PlayerSinkStatus {
	return []PlayerSinkStatus{{Request: "audio0", Name: "front"}}
}

func TestADevicesScaleAndReport(t *testing.T) {
	muted := true
	stated := frontSink()
	stated.Spec.Volume.Max = 80
	stated.Status.Observed.Mute = &muted
	cases := []struct {
		name   string
		device volumeDevice
		want   volumeDevice
	}{
		{name: "a sink with no scale", device: sinkDevice(frontSink(), 0),
			want: volumeDevice{kind: deviceSink, name: "front", max: 100, step: 5, level: 40, reported: true}},
		{name: "a sink with a scale", device: sinkDevice(stated, 2),
			want: volumeDevice{kind: deviceSink, name: "front", max: 80, step: 2, level: 40, mute: true, reported: true}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			mustMatch(t, each.device, each.want)
		})
	}
}

func TestASinkVolumeCommandIsACompleteMergePatch(t *testing.T) {
	cluster := volumeCluster()
	media := testOperator(t, cluster, make(chan struct{}, 1))
	ask := VolumeAsk{Level: 44.6, At: "2026-10-04T12:15:25.164Z"}

	mustSucceed(t, media.writeVolumeAsk(enginePlayer, sinkDevice(frontSink(), 0), ask))

	patch := onlySinkPatch(t, cluster)
	mustMatch(t, patch.uri, sinksPath+"/front/status")
	mustMatch(t, patch.contentType, "application/merge-patch+json")
	body, err := json.Marshal(patch.body)
	mustSucceed(t, err)
	mustMatch(t, string(body), `{"status":{"commands":{"volume":{"at":"2026-10-04T12:15:25.164Z","level":45,"mute":false}}}}`)
}

func TestChangingTheSecondSinkStepKeepsItsIdleAllocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := volumeCluster()
		player := twoSinkPlayer()
		player.Status.Sinks = []PlayerSinkStatus{{Request: "audio1", Name: "front"}}
		player.Status.SinkSelection = sinkSelection(player)
		cluster.players["theater"] = player
		media := testOperator(t, cluster, make(chan struct{}, 1))
		player.Spec.Sinks[0].VolumeStep = 9
		player.Spec.Sinks[1].VolumeStep = 2

		media.pass()
		media.commandVolume("house", "theater", []byte(`{"step":"up"}`))
		synctest.Wait()

		mustMatchAll(t, cluster.players["theater"].Status.Sinks, player.Status.Sinks)
		mustMatch(t, onlySinkLevel(t, cluster), 42)
	})
}

func TestAHeldKeyUsesThePlayerStepAndTheSinkMaximum(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := volumeCluster()
		cluster.sinks["front"].Spec.Volume.Max = 47
		player := cluster.players["theater"]
		player.Spec.Sinks[0].VolumeStep = 3
		media := testOperator(t, cluster, make(chan struct{}, 1))
		media.pass()
		media.focus.setMark(controllerKey("house", "sofa"), "theater")

		press(media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		mustMatch(t, onlySinkLevel(t, cluster), 43)
		cluster.sinkCommands = nil
		press(media, "KEY_VOLUMEUP", 2)
		press(media, "KEY_VOLUMEUP", 2)
		time.Sleep(volumePacing)
		synctest.Wait()
		mustMatch(t, onlySinkLevel(t, cluster), 47)
	})
}

// A key press, a repeat, and a volume/commands message each move the
// Sink one step down from the level it reports.
func TestAKeyPressAndAVolumeCommandMoveTheSink(t *testing.T) {
	cases := []struct {
		name string
		send func(*operator)
	}{
		{name: "a key", send: func(media *operator) { press(media, "KEY_VOLUMEDOWN", 1) }},
		{name: "a repeat", send: func(media *operator) { press(media, "KEY_VOLUMEDOWN", 2) }},
		{name: "a volume command", send: func(media *operator) {
			media.handleBusMessage(playerVolumeCommandsTopic(defaultTopicBase, "house", "theater"), []byte(`{"step":"down"}`))
		}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := volumeCluster()
				media := testOperator(t, cluster, make(chan struct{}, 1))
				runPlayers(media, []Player{*cluster.players["theater"]}, nil)
				media.focus.setMark(controllerKey("house", "sofa"), "theater")
				cluster.sinkCommands = nil

				each.send(media)
				synctest.Wait()

				mustMatch(t, onlySinkLevel(t, cluster), 35)
			})
		})
	}
}

func TestAPressThatMovesNoLevel(t *testing.T) {
	cases := []struct {
		name  string
		focus string
		value int
	}{
		{name: "focus on another unit", focus: "studio", value: 1},
		{name: "a release", focus: "theater", value: 0},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := volumeCluster()
				media := testOperator(t, cluster, make(chan struct{}, 1))
				runPlayers(media, []Player{*cluster.players["theater"]}, nil)
				media.focus.setMark(controllerKey("house", "sofa"), each.focus)
				cluster.sinkCommands = nil

				press(media, "KEY_VOLUMEDOWN", each.value)
				synctest.Wait()

				mustMatch(t, len(cluster.sinkCommands), 0)
			})
		})
	}
}

// The published level is a fraction of the device's maximum.
func TestAPassPublishesTheUnitsLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := volumeCluster()
		media, broker := caughtUpOperator(t, cluster)

		media.pass()

		published := mustPublishVolume(t, broker)
		mustMatch(t, published.retained, true)
		mustMatch(t, string(published.payload), `{"level":0.4,"muted":false}`)
	})
}

// A pass does not publish a level that the broker already retains, so
// a restart of the operator does not draw a volume bar on the screens.
func TestAPassPublishesNoLevelTheBrokerRetains(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := volumeCluster()
		media, broker := caughtUpOperator(t, cluster)
		media.handleBusMessage(theaterVolumeTopic(), []byte(`{"level":0.4,"muted":false}`))

		media.pass()

		mustPublishNoVolume(t, broker)
	})
}

func TestAnUnreadableSinkLeavesOtherDevicesAvailable(t *testing.T) {
	c := volumeCluster()
	c.fails[sinksPath+"/front"] = true
	c.sinks["rear"] = frontSink()
	c.sinks["rear"].Metadata.Name = "rear"
	media := testOperator(t, c, make(chan struct{}, 1))
	devices := media.sinkDevices(nil, []PlayerSinkStatus{{Name: "front"}, {Name: "rear"}})
	mustMatch(t, len(devices), 1)
	mustMatch(t, devices[0].name, "rear")
	mustFail(t, media.writeVolumeAsk(enginePlayer, volumeDevice{name: "gone", kind: "unknown"}, VolumeAsk{}))
}
