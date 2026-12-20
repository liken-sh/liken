package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

func TestDirectTVPowerSkipsCommandsPresentAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, requestingPower("old", "On"))
		api.scanned(t, "node-1")
		api.nudge()
		synctest.Wait()

		before, _ := api.television("lounge")
		mustMatch(t, before.powerCommand().ID, "old")
		mustMatch(t, before.powerResult(), nil)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)

		api.putTelevision(requestingPower("new", "Read"))
		mustMatch(t, powerReply(t, api, "new").Power, "Standby")
	})
}

func directWakeInProgress(t *testing.T) (*cecAPI, *cectest.Bus) {
	t.Helper()
	wire := busWithTV(stubbornTV())
	api := controlling(t, wire, lounge(""))
	api.scanned(t, "node-1")
	api.putTelevision(requestingPower("one", "On"))
	synctest.Wait()
	mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
	tv, _ := api.television("lounge")
	mustMatch(t, tv.powerResult().Result, "Started")
	return api, wire
}

func TestDirectTVPowerYieldsToANewRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())

		api.putTelevision(requestingPower("two", "Read"))

		mustMatch(t, powerReply(t, api, "two").Power, "Standby")
		time.Sleep(4 * cecPowerWindow)
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.GiveDevicePowerStatus(4, 0)})
	})
}

func TestDirectTVPowerYieldsToASession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())

		api.putTelevision(waking(&TelevisionSession{Player: "media/den"}))
		time.Sleep(4 * cecPowerWindow)

		mustMatch(t, len(wire.Sent()), before)
	})
}

func TestDirectTVPowerStopsWhenAnotherAdapterTakesOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())
		bus, _ := api.bus("den")
		bus.Spec.Adapters = append([]CECBusAdapter{{Machine: "node-2", Display: "bnq-0002-monitor"}}, bus.Spec.Adapters...)
		bus.Status.Adapters = append(bus.Status.Adapters, writtenNow(scannedEntry("node-2", 8)))
		api.putBus(bus)
		synctest.Wait()

		api.putTelevision(requestingPower("other", "On"))
		synctest.Wait()
		api.dropEntry("den", "node-2")
		time.Sleep(4 * cecPowerWindow)

		mustMatch(t, len(wire.Sent()), before)
		api.putTelevision(requestingPower("new", "Read"))
		mustMatch(t, powerReply(t, api, "new").Power, "Standby")
	})
}

func expireTVWatch(t *testing.T, api *cecAPI) {
	t.Helper()
	api.mutex.Lock()
	defer api.mutex.Unlock()
	for _, watcher := range api.watchers {
		if watcher.path == televisionsPath {
			watcher.events <- `{"type":"ERROR","object":{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Expired","code":410}}`
			return
		}
	}
	t.Fatal("no watch of Televisions")
}

func TestDirectTVPowerSkipsACommandWrittenDuringAWatchGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		before := len(wire.Sent())
		expireTVWatch(t, api)
		synctest.Wait()

		api.putTelevision(requestingPower("gap", "On"))
		time.Sleep(3 * time.Second)
		synctest.Wait()

		tv, _ := api.television("lounge")
		mustMatch(t, tv.powerResult(), nil)
		mustMatch(t, len(wire.Sent()), before)
		api.putTelevision(requestingPower("new", "Read"))
		mustMatch(t, powerReply(t, api, "new").Power, "Standby")
	})
}

func TestDirectTVStandbyStopsAnUnfinishedWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())

		api.putTelevision(requestingPower("two", "Standby"))

		mustMatch(t, powerReply(t, api, "two").Power, "Standby")
		time.Sleep(4 * cecPowerWindow)
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.Standby(4, 0), cec.GiveDevicePowerStatus(4, 0)})
	})
}

func TestDirectTVPowerDoesNotRepeatAfterARefusedResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		api.putTelevision(requestingPower("one", "On"))
		synctest.Wait()
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
		api.refusePowerWrites(true)
		time.Sleep(cecPowerWindow)
		api.refusePowerWrites(false)
		tv, _ := api.television("lounge")
		mustMatch(t, tv.powerResult().Result, "Started")

		wire.Add(televisionTV(cec.PowerStandby))
		api.nudge()
		time.Sleep(4 * cecPowerWindow)

		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
	})
}

func TestDirectTVPowerIgnoresTheNewTVsExistingCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())

		api.removeTelevision("lounge")
		api.putTelevision(requestingPower("replacement", "On"))
		time.Sleep(4 * cecPowerWindow)

		mustMatch(t, len(wire.Sent()), before)
		api.putTelevision(requestingPower("new", "Read"))
		mustMatch(t, powerReply(t, api, "new").Power, "Standby")
	})
}

// A slow reply can leave time for the command to change at the API
// server before the watch delivers it. Keep that event back so only
// the check at send time can prevent the TV from waking.
func TestDirectTVPowerRechecksTheRequestAfterTheTVAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		slow := televisionTV(cec.PowerStandby)
		slow.Slow = 400 * time.Millisecond
		wire.Add(slow)
		before := len(wire.Sent())
		api.putTelevision(requestingPower("one", "On"))
		synctest.Wait()
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.GiveDevicePowerStatus(4, 0)})

		api.mutex.Lock()
		api.televisions["lounge"].Status.Commands = requestingPower("two", "Read").Status.Commands
		api.version++
		api.mutex.Unlock()
		time.Sleep(time.Second)

		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
		api.nudge()
		mustMatch(t, powerReply(t, api, "two").Power, "Standby")
	})
}

func TestDirectTVPowerCanExpireWhileTheNodeRetriesItsClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		before := len(wire.Sent())
		tv := requestingPower("one", "On")
		tv.powerCommand().At = time.Now().Add(-4900 * time.Millisecond).Format(time.RFC3339Nano)
		api.refusePowerWrites(true)
		api.putTelevision(tv)
		synctest.Wait()

		time.Sleep(200 * time.Millisecond)
		api.refusePowerWrites(false)

		mustMatch(t, powerReply(t, api, "one").Reason, "Expired")
		mustMatch(t, len(wire.Sent()), before)
	})
}

// The bus and the TV arrive over separate watches. An edit can take
// effect before the watch that would cancel the command delivers it.
func TestDirectTVPowerChecksTheOwnerBeforeTheWatchCatchesUp(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*cecAPI)
	}{
		{"unreadable buses", func(api *cecAPI) { api.refusing = true }},
		{"unreadable TVs", func(api *cecAPI) { api.refusingTelevisions = true }},
		{"Listen", func(api *cecAPI) { api.buses["den"].Spec.Mode = CECListen }},
		{"removed adapter", func(api *cecAPI) { api.buses["den"].Spec.Adapters = nil }},
		{"replaced bus", func(api *cecAPI) { api.buses["den"].Metadata.UID = "another" }},
		{"other adapter", func(api *cecAPI) {
			bus := api.buses["den"]
			bus.Spec.Adapters = append([]CECBusAdapter{{Machine: "node-2", Display: "bnq-0002-monitor"}}, bus.Spec.Adapters...)
			bus.Status.Adapters = append(bus.Status.Adapters, writtenNow(scannedEntry("node-2", 8)))
		}},
		{"other TV", func(api *cecAPI) {
			other := lounge("")
			other.Metadata.Name = "den"
			api.store(other)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, wire := directWakeInProgress(t)
				before := len(wire.Sent())

				api.mutex.Lock()
				c.edit(api)
				api.version++
				api.mutex.Unlock()
				time.Sleep(4 * cecPowerWindow)

				mustMatch(t, len(wire.Sent()), before)
			})
		})
	}
}

func TestDirectTVPowerSkipsACommandWhenItCannotReadTheNewVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		before := len(wire.Sent())

		api.refuseTelevisions(true)
		api.putTelevision(requestingPower("gap", "On"))
		synctest.Wait()

		api.refuseTelevisions(false)
		api.nudge()
		synctest.Wait()
		tv, _ := api.television("lounge")
		mustMatch(t, tv.powerResult(), nil)
		mustMatch(t, len(wire.Sent()), before)

		api.putTelevision(requestingPower("new", "Read"))
		mustMatch(t, powerReply(t, api, "new").Power, "Standby")
	})
}
