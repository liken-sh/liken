package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func observing(t *testing.T) *world {
	w := studio(t)
	w.editRoom(2, doc{"mode": "Observe"})
	w.start()
	return w
}

func TestObserveTracksPlayerControlWithoutWritingToOtherObjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.condition("Ready", "True")
		w.condition("Observing", "True")
		w.check(roomKey, "status.comparison", doc{"trigger": "Route", "proposed": "use amp input MPLAY"})
		w.zone(doc{"input": "OTHER"})
		w.check(roomKey, "status.comparison.trigger", "Input")
		w.player(doc{"active": true})
		w.check(roomKey, "status.comparison", doc{"trigger": "Playback", "proposed": "wake and select MPLAY"})
		w.player(doc{"active": false, "awake": false})
		w.check(roomKey, "status.comparison.trigger", "Sleep")
		w.player(doc{"awake": true})
		w.check(roomKey, "status.comparison.trigger", "Screen")
		w.player(doc{"inputAsk": press(1, "show")})
		w.check(roomKey, "status.comparison.proposed", "select MPLAY and show panel")
		w.player(doc{"inputAsk": press(2, "ensure")})
		w.check(roomKey, "status.comparison.proposed", "select MPLAY")
		w.player(doc{"volumeAsk": doc{"at": now(), "id": 3, "level": 56}})
		w.check(roomKey, "status.comparison.proposed", "set level 56 and mute false")
		w.player(doc{"power": "Off", "powerAsk": press(4, "off")})
		w.check(roomKey, "status.comparison.proposed", "check power before standby")
		w.check(roomKey, "metadata.finalizers", nil)
		w.check(roomKey, "status.binding", nil)
		if len(w.writes[receiverKey])+len(w.writes[tvKey])+len(w.writes[controlKey]) != 0 {
			t.Fatal("observe wrote to a device or player control")
		}
		if w.watches["plays"] != nil {
			t.Fatal("the operator opened a watch on Plays")
		}
	})
}

func TestObserveNeedsTheSelectedPlayerControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.change(playerKey, doc{"spec": doc{"control": doc{"mode": "Local"}}})
		w.condition("Ready", "False")
		w.condition("Observing", "True")
		w.check(roomKey, "status.comparison", nil)
	})
}

func TestObserveAdoptsExistingRequestsAndIgnoresExpiredOrRepeatedPresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.player(doc{"session": "new", "inputAsk": press(5, "ensure")})
		expired := press(6, "show")
		time.Sleep(5 * time.Second)
		w.player(doc{"inputAsk": expired})
		w.check(roomKey, "status.comparison.trigger", "Route")
		w.player(doc{"inputAsk": nil})
		w.player(doc{"inputAsk": press(6, "show")})
		w.check(roomKey, "status.comparison.trigger", "Route")
		w.player(doc{"inputAsk": press(7, "ensure")})
		w.check(roomKey, "status.comparison.trigger", "ensure")
	})
}

func TestObserveDoesNotSuggestWakingAPlayerThatIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.player(doc{"power": "Off", "active": true, "powerAsk": press(1, "off")})
		w.player(doc{"awake": false})
		w.player(doc{"awake": true})
		w.check(roomKey, "status.comparison.proposed", "check power before standby")
	})
}

func TestObservationDoesNotPromiseAnInvisiblePicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.editRoom(2, doc{"mode": "Observe"})
		w.status(displayKey, doc{"surfaces": nil})
		w.zone(doc{"input": "MPLAY"})
		w.start()
		w.player(doc{"inputAsk": press(1, "show")})
		w.check(roomKey, "status.comparison.proposed", "leave equipment alone")
	})
}

func TestObserveRespectsTheReceiverCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.player(doc{"volumeAsk": doc{"at": now(), "id": 1, "level": 80}})
		w.check(roomKey, "status.comparison.proposed", "leave equipment alone")
		w.editRoom(3, doc{"volume": doc{"target": "Sinks"}})
		w.player(doc{"volumeAsk": doc{"at": now(), "id": 2, "level": 40}})
		w.check(roomKey, "status.comparison.proposed", "adjust sinks")
	})
}

func TestObserveRetainsAPlaybackStartThroughAStatusConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.failNext(roomKey, 409)
		w.player(doc{"active": true})
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(roomKey, "status.comparison.trigger", "Playback")
		w.check(receiverKey, "status.commands", nil)
	})
}
