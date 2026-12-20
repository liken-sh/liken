package main

import (
	"testing"
	"testing/synctest"
)

func observing(t *testing.T) *world {
	w := studio(t)
	w.change(roomKey, doc{"spec": doc{"mode": "Observe"}})
	w.change(playerKey, doc{"spec": doc{"control": nil}, "status": doc{"panel": "On", "control": nil, "receiver": doc{"name": "amp", "input": "MPLAY"}}})
	w.status(controlKey, doc{"player": nil})
	w.change(receiverKey, doc{"spec": doc{"controlMode": "Legacy"}, "status": doc{"controlMode": "Legacy", "session": doc{"player": "media/player", "input": "MPLAY", "awake": true}}})
	w.change(tvKey, doc{"spec": doc{"controlMode": "Legacy"}, "status": doc{"controlMode": "Legacy", "session": doc{"player": "media/player", "display": "panel", "awake": true}}})
	w.start()
	return w
}

func TestObserveComparesLegacyDecisionsAndKeepsTheLastMismatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.condition("Ready", "True")
		w.condition("Observing", "True")
		w.check(roomKey, "status.comparison.verdict", "Match")
		w.change(playKey, resource(playKey, "Play", doc{"players": []string{"player"}}, doc{"phase": "Starting"}))
		w.check(roomKey, "status.comparison.trigger", "Playback")
		w.status(receiverKey, doc{"session": doc{"active": true}})
		w.status(tvKey, doc{"session": doc{"wokeAt": now()}})
		w.check(roomKey, "status.comparison.verdict", "Match")
		w.status(receiverKey, doc{"session": doc{"input": "GAME"}})
		w.check(roomKey, "status.comparison.verdict", "Mismatch")
		mismatch := w.get(roomKey, "status.comparison.lastMismatch")
		if mismatch == nil {
			t.Fatal("route disagreement was not recorded")
		}
		w.status(receiverKey, doc{"session": doc{"input": "MPLAY", "inputAsk": press(1, "show")}})
		w.check(roomKey, "status.comparison.trigger", "show")
		w.check(roomKey, "status.comparison.verdict", "Unknown")
		w.status(tvKey, doc{"session": doc{"showAt": now()}})
		w.check(roomKey, "status.comparison.verdict", "Match")
		w.check(roomKey, "status.comparison.lastMismatch", mismatch)
		w.status(receiverKey, doc{"session": nil})
		w.check(roomKey, "status.comparison.verdict", "Unknown")
		w.check(roomKey, "metadata.finalizers", nil)
		w.check(roomKey, "status.binding", nil)
		if len(w.writes[receiverKey])+len(w.writes[tvKey])+len(w.writes[controlKey]) != 0 {
			t.Fatalf("observe wrote to a device or player control")
		}
	})
}

func TestObserveAfterHandoffUsesOnlyPlayerControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.change(roomKey, doc{"spec": doc{"mode": "Observe"}})
		w.start()
		w.player(doc{"inputAsk": press(1, "ensure")})
		w.check(roomKey, "status.comparison.trigger", "ensure")
		w.check(roomKey, "status.comparison.legacy", nil)
		w.check(roomKey, "status.comparison.verdict", nil)
		w.check(receiverKey, "status.commands", nil)
		w.check(controlKey, "status.provider", nil)
	})
}

func TestObserveTracksEachSessionPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.zone(doc{"input": "OTHER"})
		w.check(roomKey, "status.comparison.trigger", "Input")
		w.status(receiverKey, doc{"session": doc{"awake": false}})
		w.check(roomKey, "status.comparison.trigger", "Sleep")
		w.status(receiverKey, doc{"session": doc{"awake": true}})
		w.check(roomKey, "status.comparison.trigger", "Screen")
		w.status(receiverKey, doc{"session": doc{"volumeAsk": doc{"at": now(), "level": 56}}})
		w.check(roomKey, "status.comparison.trigger", "Volume")
		w.check(roomKey, "status.comparison.verdict", "Match")
		w.status(receiverKey, doc{"session": doc{"powerAsk": press(1, "off")}})
		w.check(roomKey, "status.comparison.trigger", "off")
		w.status(tvKey, doc{"session": doc{"powerReadAt": now()}})
		w.check(roomKey, "status.comparison.verdict", "Match")
		w.change(playerKey, doc{"spec": doc{"power": "Off"}})
		w.check(roomKey, "status.comparison.verdict", "Unknown")
		w.status(tvKey, doc{"session": nil})
		w.check(roomKey, "status.comparison.verdict", "Unknown")
		w.status(tvKey, doc{"session": doc{"player": "media/player", "display": "another"}})
		w.check(roomKey, "status.comparison.verdict", "Mismatch")
		w.status(playerKey, doc{"receiver": doc{"name": "another"}})
		w.check(roomKey, "status.comparison.verdict", "Mismatch")
	})
}

func TestVolumeComparisonWarnsWhenSwitchingToSinks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.editRoom(2, doc{"volume": doc{"target": "Sinks"}})
		w.status(receiverKey, doc{"session": doc{"volumeAsk": doc{"level": 30, "at": now()}}})
		w.check(roomKey, "status.comparison.verdict", "Mismatch")
	})
}

func TestIndeterminateLegacyEvidenceIsNotAMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := observing(t)
		w.zone(doc{"input": nil})
		w.status(receiverKey, doc{"session": doc{"inputAsk": press(1, "ensure")}})
		w.check(roomKey, "status.comparison.verdict", "Unknown")
		w.status(playerKey, doc{"receiver": nil})
		w.status(receiverKey, doc{"session": doc{"volumeAsk": doc{"level": 20, "at": now()}}})
		w.check(roomKey, "status.comparison.verdict", "Unknown")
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
