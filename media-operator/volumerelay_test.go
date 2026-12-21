package main

// These tests run the volume engine inside the operator, against the
// fake API server of operate_test.go and the fake broker of bus_test.go.

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/informer"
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
	maxPercent, stepPercent, muted := 80, 2, true
	stated := frontSink()
	stated.Spec.Volume = &SinkVolume{Max: &maxPercent, Step: &stepPercent}
	stated.Status.Observed.Mute = &muted
	cases := []struct {
		name   string
		device volumeDevice
		want   volumeDevice
	}{
		{name: "a sink with no scale", device: sinkDevice(frontSink()),
			want: volumeDevice{kind: deviceSink, name: "front", max: 100, step: 5, level: 40, reported: true}},
		{name: "a sink with a scale", device: sinkDevice(stated),
			want: volumeDevice{kind: deviceSink, name: "front", max: 80, step: 2, level: 40, mute: true, reported: true}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			mustMatch(t, each.device, each.want)
		})
	}
}

// An audio-operator that serves spec.volume as an integer still gives
// a Sink that converts, with the integer as spec.volume.level.
func TestASinkWithAnIntegerVolumeConverts(t *testing.T) {
	object := asUnstructured(map[string]any{
		"apiVersion": sinkAPIVersion, "kind": "Sink",
		"metadata": map[string]any{"name": "front"},
		"spec":     map[string]any{"volume": 60},
	})

	sink, err := informer.Convert[Sink](object)

	mustSucceed(t, err)
	mustMatch(t, *sink.Spec.Volume.Level, 60)
	maxPercent, step := sinkScale(&sink)
	mustMatch(t, maxPercent, 100.0)
	mustMatch(t, step, 5.0)
}

// A volume request on a Sink rounds the level to a whole number.
func TestAVolumeAskOnASinkNamesThePlayer(t *testing.T) {
	cluster := volumeCluster()
	media := testOperator(t, cluster, make(chan struct{}, 1))

	err := media.writeVolumeAsk("house/theater", sinkDevice(frontSink()),
		VolumeAsk{Level: 44.6, Mute: true, At: "2026-10-04T12:15:25.164Z"})

	mustSucceed(t, err)
	mustMatch(t, len(cluster.sinkSessions), 1)
	applied := cluster.sinkSessions[0]
	mustMatch(t, applied.name, "front")
	mustMatch(t, applied.manager, applyFieldManager)
	mustMatch(t, applied.session.Player, "house/theater")
	mustMatch(t, *applied.session.VolumeAsk, SinkVolumeAsk{Level: 45, Mute: true, At: "2026-10-04T12:15:25.164Z"})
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
				cluster.sinkSessions = nil

				each.send(media)
				synctest.Wait()

				mustMatch(t, onlySinkRequest(t, cluster).Level, 35)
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
				cluster.sinkSessions = nil

				press(media, "KEY_VOLUMEDOWN", each.value)
				synctest.Wait()

				mustMatch(t, len(cluster.sinkSessions), 0)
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
	devices := media.sinkDevices([]PlayerSinkStatus{{Name: "front"}, {Name: "rear"}})
	mustMatch(t, len(devices), 1)
	mustMatch(t, devices[0].name, "rear")
	mustFail(t, media.writeVolumeAsk(enginePlayer, volumeDevice{name: "gone", kind: "unknown"}, VolumeAsk{}))
}
