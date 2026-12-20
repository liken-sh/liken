package main

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func receiverFirst(t *testing.T) *world {
	w := studio(t)
	w.editRoom(2, doc{"wake": doc{"strategy": "ReceiverFirst"}})
	w.start()
	return w
}

func TestReceiverFirstSettlesFromObservedPowerAndInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.zone(doc{"power": "Standby"})
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		w.check(receiverKey, "status.commands.route.input", "MPLAY")
		w.check(receiverKey, "status.commands.route.soundMode", "STEREO")
		w.check(tvKey, "status.commands", nil)
		id := w.get(receiverKey, "status.commands.route.id")
		w.status(receiverKey, doc{"results": doc{"route": doc{"id": id, "result": "Sent"}}})
		w.zone(doc{"input": "MPLAY"})
		time.Sleep(4 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands", nil)

		w.zone(doc{"power": "On"})
		time.Sleep(2 * time.Second)
		w.zone(doc{"volume": "19"})
		w.player(doc{"inputAsk": press(1, "show")})
		time.Sleep(time.Second - time.Millisecond)
		synctest.Wait()
		w.check(tvKey, "status.commands", nil)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "On")
		w.check(tvKey, "status.commands.power.display", "panel")
		w.check(tvKey, "status.commands.power.at", now())
		w.check(roomKey, "status.commands.power.id", w.get(tvKey, "status.commands.power.id"))
		w.check(receiverKey, "status.commands.route.id", id)
	})
}

func TestReceiverFirstLimitsTheWholeWaitToEightSeconds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		report doc
	}{
		{"missing confirmation", doc{"input": "GAME"}},
		{"late confirmation", doc{"input": "MPLAY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.player(doc{"awake": false})
				w.player(doc{"active": true})
				id := w.get(receiverKey, "status.commands.route.id")
				w.check(tvKey, "status.sources.panel.ready", true)
				time.Sleep(6 * time.Second)
				w.player(doc{"inputAsk": press(1, "ensure")})
				w.player(doc{"inputAsk": press(2, "show")})
				w.player(doc{"awake": true})
				w.zone(tc.report)
				time.Sleep(2*time.Second - time.Millisecond)
				synctest.Wait()
				w.check(tvKey, "status.commands", nil)
				w.check(receiverKey, "status.commands.route.id", id)
				time.Sleep(time.Millisecond)
				synctest.Wait()
				w.check(tvKey, "status.commands.power.at", now())
				power := w.get(tvKey, "status.commands.power.id")
				w.zone(doc{"input": "MPLAY"})
				time.Sleep(10 * time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power.id", power)
			})
		})
	}
}

func TestReceiverFirstSkipsSettlingWhenTheRouteIsAlreadyLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.zone(doc{"input": "MPLAY"})
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		w.check(tvKey, "status.commands.power.display", "panel")
	})
}

func TestReceiverFirstUsesTheRoomSettleTime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seconds int
	}{{"immediate", 0}, {"five seconds", 5}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.editRoom(3, doc{"wake": doc{"settleSeconds": tc.seconds}})
				w.player(doc{"active": true})
				w.check(tvKey, "status.commands", nil)
				w.zone(doc{"input": "MPLAY"})
				time.Sleep(time.Duration(tc.seconds) * time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power.at", now())
			})
		})
	}
}

func TestReceiverFirstCancelsAWait(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(*world)
	}{
		{"input change after loss", func(w *world) {
			w.status(receiverKey, doc{"conditions": []doc{direct("Connected")[0]}})
			w.status(receiverKey, doc{"conditions": direct("Connected"), "zones": doc{"main": doc{"input": "GAME"}}})
		}},
		{"manual off", func(w *world) { w.zone(doc{"power": "Off"}) }},
		{"manual input", func(w *world) { w.zone(doc{"input": "GAME"}) }},
		{"manual power", func(w *world) { w.zone(doc{"power": "Standby"}) }},
		{"room quiet", func(w *world) { w.player(doc{"awake": false, "active": false}) }},
		{"new session", func(w *world) { w.player(doc{"session": "other"}) }},
		{"config edit", func(w *world) { w.editRoom(3, doc{"wake": doc{"strategy": "Parallel"}}) }},
		{"new route", func(w *world) { w.status(receiverKey, doc{"commands": doc{"route": doc{"id": "other"}}}) }},
		{"new show", func(w *world) { w.status(tvKey, doc{"commands": doc{"show": doc{"id": "other"}}}) }},
		{"new leader", func(w *world) { w.stop(); w.start() }},
		{"watch gap", func(w *world) {
			w.server.SetDown(true)
			synctest.Wait()
			w.server.SetDown(false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.player(doc{"active": true})
				w.zone(doc{"input": "MPLAY"})
				tc.cancel(w)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power", nil)
			})
		})
	}
}

func TestReceiverFirstGivesWayToAPowerRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.player(doc{"active": true})
		w.zone(doc{"input": "MPLAY"})
		time.Sleep(2 * time.Second)
		w.player(doc{"power": "Off", "powerAsk": press(1, "off")})
		time.Sleep(2 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Standby")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Standby")
	})
}

func TestReceiverFirstCannotTakeBackTheTVBeforeTheWatchCatchesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.player(doc{"active": true})
		w.beforeWatch(tvKey, doc{"status": doc{"commands": doc{"power": doc{"id": "other", "power": "Standby"}}}})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.id", "other")
		w.check(roomKey, "status.commands.power", nil)
	})
}

func TestReceiverFirstDropsAnOverdueWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.player(doc{"active": true})
		time.Sleep(6 * time.Second)
		// A slow read for a volume report holds the operator past
		// both the wake deadline and the command's five-second life.
		w.onNextRead(roomsPath, func() int {
			time.Sleep(8 * time.Second)
			return 0
		})
		w.zone(doc{"volume": "21"})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands", nil)
	})
}

func TestReceiverFirstRetriesTheSameTVRequest(t *testing.T) {
	for _, tc := range []struct{ code, attempts int }{{409, 2}, {500, 1}} {
		t.Run(http.StatusText(tc.code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.player(doc{"active": true})
				before := len(w.writes[tvKey])
				w.failNext(tvKey, tc.code)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				writes := w.writes[tvKey][before:]
				if len(writes) != tc.attempts {
					t.Fatalf("got %d TV writes, want %d", len(writes), tc.attempts)
				}
				first := lookup(writes[0], "status.commands.power.id")
				w.check(tvKey, "status.commands.power.id", first)
				w.check(roomKey, "status.commands.power.id", first)
			})
		})
	}
}

func TestReceiverFirstRetriesTheRouteBeforeTheTV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := receiverFirst(t)
		w.zone(doc{"input": "MPLAY"})
		w.failNext(receiverKey, 409)
		w.player(doc{"active": true})
		w.check(tvKey, "status.commands", nil)
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.route.power", "On")
		w.check(tvKey, "status.commands.power.display", "panel")
	})
}

func TestReceiverOnlyWakesWithoutATV(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.editRoom(2, doc{"televisionRef": nil, "displayRef": nil})
		w.start()
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands", nil)
	})
}

func TestReceiverFirstRechecksAnInterruptedConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		report doc
		delay  time.Duration
	}{
		{"settle again", doc{"input": "MPLAY"}, 3 * time.Second},
		{"keep original deadline", doc{"input": nil}, 4 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := receiverFirst(t)
				w.player(doc{"active": true})
				w.zone(doc{"input": "MPLAY"})
				time.Sleep(2 * time.Second)
				w.status(receiverKey, doc{"conditions": []doc{direct("Connected")[0]}})
				time.Sleep(2 * time.Second)
				w.check(tvKey, "status.commands", nil)
				w.status(receiverKey, doc{"conditions": direct("Connected"), "zones": doc{"main": tc.report}})
				time.Sleep(tc.delay)
				synctest.Wait()
				w.check(tvKey, "status.commands.power.at", now())
			})
		})
	}
}
