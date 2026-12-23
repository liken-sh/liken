package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func (w *world) zone(z doc) { w.status(receiverKey, doc{"zones": doc{"main": z}}) }

func TestHomeReturnsFromAnAppEvenWithTheRightReceiverInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.zone(doc{"input": "MPLAY"})
		w.start()
		w.check(controlKey, "status.provider.inputSelected", true)
		w.player(doc{"inputAsk": press(1, "ensure")})
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands", nil)
		w.player(doc{"inputAsk": press(2, "show")})
		w.check(tvKey, "status.commands.show.display", "panel")
		id := w.get(tvKey, "status.commands.show.id")
		w.status(tvKey, doc{"results": doc{"show": doc{"id": id, "result": "Failed"}}})
		w.zone(doc{"input": "GAME"})
		w.check(controlKey, "status.provider.inputSelected", false)
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands.show.id", id)
		w.player(doc{"inputAsk": press(3, "ensure")})
		w.check(receiverKey, "status.commands.route.input", "MPLAY")
		w.check(receiverKey, "status.commands.route.soundMode", "STEREO")
		w.check(receiverKey, "status.commands.route.power", nil)
		w.check(tvKey, "status.commands.show.id", id)
	})
}

func TestHomeCannotSwitchLaterWhenTheSurfaceAppears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.status(displayKey, doc{"surfaces": []doc{{"claim": "media/movie"}, {"claim": "other/idle", "region": "full"}}})
		w.start()
		w.player(doc{"inputAsk": press(1, "show")})
		w.check(tvKey, "status.sources.panel.ready", false)
		w.status(displayKey, doc{"surfaces": []doc{{"claim": "media/movie", "region": "full"}, {"claim": "media/idle", "region": "full"}}})
		w.check(tvKey, "status.sources.panel.claim", "media/movie")
		w.check(tvKey, "status.commands", nil)
	})
}

func TestHomeDuringWakeIsCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.player(doc{"awake": false, "active": true})
		w.start()
		w.player(doc{"awake": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		id := w.get(receiverKey, "status.commands.route.id")
		w.player(doc{"inputAsk": press(1, "show")})
		w.check(receiverKey, "status.commands.route.id", id)
		w.check(tvKey, "status.commands.show", nil)
	})
}

func TestVolumeFollowsTheKnobAndAcceptsOnlyIncreasingFreshIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.change(roomKey, doc{"spec": doc{"volume": doc{"indicator": "External", "step": 0.5}}})
		w.change(receiverKey, doc{"spec": doc{"volume": doc{"max": 65}}})
		w.zone(doc{"volumeMax": "60", "volumeMaxFixed": true})
		w.start()
		w.check(controlKey, "status.provider.volume", doc{"level": 30.5, "min": 0, "max": 60, "mute": false, "step": 0.5, "indicator": "External", "reachable": true})
		request := func(id int, level float64) {
			w.player(doc{"volumeAsk": doc{"id": id, "at": now(), "level": level, "mute": true}})
		}
		request(4, 31)
		w.check(receiverKey, "status.commands.volume.level", 31)
		w.check(receiverKey, "status.commands.volume.mute", true)
		id := w.get(receiverKey, "status.commands.volume.id")
		w.zone(doc{"volume": "22", "mute": false})
		w.check(controlKey, "status.provider.volume.level", 22)
		request(1, 45)
		request(4, 31)
		w.check(receiverKey, "status.commands.volume.id", id)
		request(5, 61)
		w.check(receiverKey, "status.commands.volume.id", id)
		w.check(receiverKey, "status.commands.route", nil)
		w.status(receiverKey, doc{"conditions": []doc{direct("Connected")[0]}})
		w.check(controlKey, "status.provider.volume.reachable", false)
		request(6, 25)
		w.status(receiverKey, doc{"conditions": direct("Connected")})
		w.check(receiverKey, "status.commands.volume.id", id)
		w.editRoom(2, doc{"volume": doc{"target": "Sinks"}})
		w.check(controlKey, "status.provider.volume", nil)
	})
}

// A Denon lowers its reported maximum as the volume falls. A changed scale
// makes media-operator end the hold, so the ceiling has to stay put.
func TestVolumeCeilingHoldsWhileTheReportedMaximumMoves(t *testing.T) {
	for _, reported := range []struct{ level, max string }{
		{"70", "86"}, {"46", "73"}, {"42", "70.5"}, {"23", "59"},
	} {
		t.Run(reported.level, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.change(roomKey, doc{"spec": doc{"volume": doc{"max": 72, "step": 0.5}}})
				w.zone(doc{"volume": reported.level, "volumeMax": reported.max})
				w.start()
				w.check(controlKey, "status.provider.volume.max", 72)
				w.player(doc{"volumeAsk": doc{"id": 1, "at": now(), "level": 71, "mute": false}})
				w.check(receiverKey, "status.commands.volume.level", 71)
			})
		})
	}
}

func TestTVRequestsCarryTheirOriginalTimeAndAreScopedToTheDisplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		req := doc{"id": "one", "action": "Sleep", "at": now(), "cause": "Standby"}
		w.status(tvKey, doc{"requests": doc{"panel": req}})
		w.start()
		w.status(tvKey, doc{"requests": doc{"other": req}})
		w.check(controlKey, "status.provider.screenAsk", nil)
		at := now()
		time.Sleep(time.Second)
		w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "two", "at": at}}})
		w.check(controlKey, "status.provider.screenAsk", doc{"id": 1, "action": "Sleep", "at": at, "cause": "Standby"})
		w.check(playerKey, "spec.power", "On")
		w.check(tvKey, "status.sources.panel.ready", true)
		w.player(doc{"awake": false})
		w.check(tvKey, "status.sources.panel.ready", false)
		w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "three", "action": "Wake", "at": now(), "cause": "SetStreamPath"}}})
		w.check(controlKey, "status.provider.screenAsk.id", 2)
		w.check(controlKey, "status.provider.screenAsk.action", "Wake")
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestExpiredAndFuturePressesDoNotAct(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		before := now()
		time.Sleep(5 * time.Second)
		w.player(doc{"powerAsk": doc{"id": 1, "action": "off", "at": before}, "inputAsk": doc{"id": 1, "action": "show", "at": time.Now().Add(time.Second).Format(time.RFC3339Nano)}})
		w.status(tvKey, doc{"requests": doc{"panel": doc{"id": "old", "action": "Sleep", "at": before}}})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(controlKey, "status.provider.screenAsk", nil)
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands", nil)
	})
}

func TestHomeKeepsTheOriginalTimeOnBothDevices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		ask := press(1, "show")
		time.Sleep(4900 * time.Millisecond)
		w.player(doc{"inputAsk": ask})
		w.check(tvKey, "status.commands.show.at", ask["at"])
		w.check(receiverKey, "status.commands.route.at", ask["at"])
	})
}
