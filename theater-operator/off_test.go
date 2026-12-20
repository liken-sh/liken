package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestOffFallsBackToTheLastReportOnlyAfterThreeSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		cond := direct("InCharge")
		cond[1] = doc{"type": "Reachable", "status": "Unknown", "reason": "NoPowerStatus"}
		w.status(tvKey, doc{"conditions": cond})
		w.status(receiverKey, doc{"capabilities": doc{"standby": false}})
		w.start()
		w.player(doc{"power": "Off", "awake": false, "active": true, "powerAsk": press(1, "off")})
		time.Sleep(3*time.Second - time.Millisecond)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		w.check(tvKey, "status.sources.panel.ready", true)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Standby")
		w.check(tvKey, "status.sources.panel.ready", false)
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestOffUsesTheTVReportBeforeTheReceiver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		id := w.get(tvKey, "status.commands.power.id")
		w.status(tvKey, doc{"results": doc{"power": doc{"id": id, "result": "Sent", "power": "Standby"}}})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.sources.panel.ready", false)
	})
}

func TestOffWithoutATelevision(t *testing.T) {
	for _, tc := range []struct {
		power string
		want  any
	}{{"On", "Standby"}, {"Standby", nil}, {"", nil}} {
		t.Run(tc.power, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.editRoom(2, doc{"televisionRef": nil, "displayRef": nil})
				w.zone(doc{"power": tc.power})
				w.start()
				w.condition("Ready", "True")
				w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
				w.check(receiverKey, "status.commands.route.power", tc.want)
				w.check(tvKey, "status.commands", nil)
			})
		})
	}
}

func TestOffCannotOverrideANewerPowerCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		w.status(tvKey, doc{"commands": doc{"power": doc{"power": "On", "id": "other"}}})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.id", "other")
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestOffAtStartupKeepsTheSourceDarkUntilTheScreenWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.change(playerKey, doc{"spec": doc{"power": "Off"}})
		w.player(doc{"power": "Off", "active": true, "awake": false, "powerAsk": press(1, "off")})
		w.start()
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
		w.check(tvKey, "status.commands", nil)
		w.check(receiverKey, "status.commands", nil)
		w.player(doc{"power": "On", "awake": true, "powerAsk": nil})
		w.check(tvKey, "status.sources.panel.ready", true)
		w.check(tvKey, "status.commands.power.power", "On")
	})
}

func TestAQuickWakeSupersedesAnOffPressInTheSameReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.player(doc{"awake": false})
		w.start()
		w.player(doc{"power": "On", "awake": true, "powerAsk": press(1, "off")})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "On")
		w.check(receiverKey, "status.commands.route.power", "On")
		w.check(tvKey, "status.sources.panel.ready", true)
	})
}

func TestPowerOnCancelsAReadBeforeTheWakeArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		w.check(tvKey, "status.commands.power.power", "Read")
		w.player(doc{"power": "On", "powerAsk": nil})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestPowerReadCannotRenewAnExpiringPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		ask := press(1, "off")
		time.Sleep(4900 * time.Millisecond)
		w.player(doc{"power": "Off", "awake": false, "powerAsk": ask})
		time.Sleep(3 * time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.sources.panel.ready", false)
	})
}

func TestWithdrawalCancelsAReadEvenWhileThePlayerStaysOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
		id := w.get(tvKey, "status.commands.power.id")
		w.player(doc{"powerAsk": nil})
		w.status(tvKey, doc{"results": doc{"power": doc{"id": id, "power": "On", "result": "Sent"}}})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(tvKey, "status.commands.power.power", "Read")
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
	})
}
