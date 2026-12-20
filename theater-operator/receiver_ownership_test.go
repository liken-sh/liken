package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestNewerDecisionWinsDuringDelayedWakeConflict(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		change    doc
	}{
		{"manual input", receiverKey, doc{"zones": doc{"main": doc{"input": "GAME"}}}},
		{"new route", receiverKey, doc{"commands": doc{"route": doc{"id": "other", "input": "GAME"}}}},
		{"other display", tvKey, doc{"commands": doc{"show": doc{"id": "other", "display": "projector"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.player(doc{"active": true})
				route := w.get(receiverKey, "status.commands.route.id")
				w.status(receiverKey, doc{
					"zones":   doc{"main": doc{"power": "On", "input": "MPLAY"}},
					"results": doc{"route": doc{"id": route, "result": "Sent"}},
				})
				w.failNext(tvKey, 409)
				time.Sleep(3 * time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power", nil)
				w.checkWakeAttempt()
				w.status(tc.key, tc.change)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power", nil)
			})
		})
	}
}

func (w *world) checkWakeAttempt() {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, patch := range w.writes[tvKey] {
		if lookup(patch, "status.commands.power.power") == "On" {
			return
		}
	}
	w.t.Fatal("no TV wake attempted at the end of the settling delay")
}

func TestEachRoomKeepsItsOwnWakeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.addStudio("-second")
		spec := doc{"wake": doc{"strategy": "ReceiverFirst"}}
		w.editRoom(2, spec)
		w.change(roomKey+"-second", doc{"spec": spec})
		w.start()
		w.player(doc{"active": true})
		time.Sleep(time.Second)
		w.status(controlKey+"-second", doc{"player": doc{"active": true}})
		w.status(receiverKey+"-second", doc{"zones": doc{"main": doc{"input": "MPLAY"}}})
		time.Sleep(3 * time.Second)
		synctest.Wait()
		w.check(tvKey+"-second", "status.commands.power.display", "panel-second")
		w.check(tvKey, "status.commands.power", nil)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.display", "panel")
	})
}

func TestManualInputAfterLateConfirmationCancelsTheTVRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.player(doc{"active": true})
		w.failNext(tvKey, 409)
		time.Sleep(8 * time.Second)
		synctest.Wait()
		w.checkWakeAttempt()
		w.check(tvKey, "status.commands.power", nil)

		w.failNext(tvKey, 409)
		w.zone(doc{"input": "MPLAY"})
		w.check(tvKey, "status.commands.power", nil)
		w.zone(doc{"input": "GAME"})
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power", nil)
	})
}
