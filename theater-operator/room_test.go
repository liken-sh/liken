package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestStartupAdoptsTheAwakeScreenAndAPlayStillWakesTheRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.player(doc{"inputAsk": press(1, "show")})
		w.start()
		w.condition("Ready", "True")
		w.condition("Observing", "False")
		w.check(roomKey, "metadata.finalizers", []string{"theater.liken.sh/control"})
		w.check(roomKey, "status.binding.control.uid", "remote-uid")
		w.check(controlKey, "status.provider.leaseRef.holderIdentity", w.lease.Holder())
		w.check(controlKey, "status.provider.volume", doc{"level": 30.5, "mute": false, "min": 0, "max": 70, "step": 1, "indicator": "Player", "reachable": true})
		w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": "media/idle"})
		w.check(tvKey, "status.commands", nil)
		w.check(receiverKey, "status.commands", nil)
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		w.check(receiverKey, "status.commands.route.input", "MPLAY")
		w.check(receiverKey, "status.commands.route.soundMode", "STEREO")
		w.check(tvKey, "status.commands.power.display", "panel")
		w.check(tvKey, "status.commands.power.power", "On")
		route := w.get(receiverKey, "status.commands.route.id")
		w.status(receiverKey, doc{"results": doc{"route": doc{"id": route, "result": "Failed", "reason": "Disconnected"}}})
		w.check(roomKey, "status.commands.route.result", "Failed")
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands.route.id", route)
		w.player(doc{"active": false, "awake": false})
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
		w.check(tvKey, "status.commands.power", nil)
	})
}

func TestOffWaitsForMatchingReadAndWithdrawsWithStandby(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.change(playerKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"power": "Off"}})
		w.player(doc{"powerAsk": press(1, "off"), "awake": false, "power": "Off", "generation": 2})
		w.check(tvKey, "status.commands", nil)
		w.status(playerKey, doc{"control": doc{"observedGeneration": 2}})
		w.check(tvKey, "status.commands.power.power", "Read")
		id := w.get(tvKey, "status.commands.power.id")
		w.status(tvKey, doc{"results": doc{"power": doc{"id": "older", "power": "Standby", "result": "Sent"}}})
		w.check(tvKey, "status.sources.panel.ready", true)
		w.status(tvKey, doc{"results": doc{"power": doc{"id": id, "power": "ToOn", "result": "Sent"}}})
		w.check(receiverKey, "status.commands.route.power", "Standby")
		w.check(tvKey, "status.commands.power.power", "Standby")
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
	})
}
