package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

func readyDirectSource(t *testing.T, tv Television) (*cecAPI, *cectest.Bus) {
	t.Helper()
	wire := fakeCECBus()
	api := controlling(t, wire, tv)
	api.scanned(t, "node-1")
	runEventedLoop(t, api)
	api.waitForTelevision(t, "lounge", func(tv Television) bool {
		return conditionOf(tv.Status.Conditions, conditionControlReady).Reason == reasonDirectControl
	})
	api.surface("media/screen", "full")
	synctest.Wait()
	return api, wire
}

func wakingAfterStandby(t *testing.T) (*cecAPI, *cectest.Bus) {
	t.Helper()
	api, wire := readyDirectSource(t, sourceTV(true))
	pickTheDisplay(wire)
	synctest.Wait()
	mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
	wire.Send(cec.Standby(0, 4))
	synctest.Wait()

	startSlowWake(t, api, wire)
	return api, wire
}

func startSlowWake(t *testing.T, api *cecAPI, wire *cectest.Bus) {
	t.Helper()
	booting := televisionTV(cec.PowerStandby)
	booting.Transition = 1000
	wire.Add(booting)
	tv := directWakeTV(true)
	api.putTelevision(tv)
	synctest.Wait()
	mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
}

func TestDirectWakeAnswersTheReceiverAndTVBeforeItsFirstClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, wire := wakingAfterStandby(t)
		before := len(wire.Sent())
		wire.Send(cec.NewMessage(cec.AddressAudioSystem, cec.AddressBroadcast, cec.OpRequestActiveSource))
		askForTheSource(wire)
		synctest.Wait()
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.ActiveSource(4, 0x1300), cec.ActiveSource(4, 0x1300)})
	})
}

func TestDirectWakeAnswersBeforeTheAdapterHasHeardARoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := readyDirectSource(t, sourceTV(true))
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 0)
		startSlowWake(t, api, wire)
		askForTheSource(wire)
		synctest.Wait()
		mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
	})
}

func TestDirectWakeLeavesLaterRoutingAlone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message cec.Message
	}{
		{"standby", cec.Standby(0, 4)},
		{"TV input", cec.NewMessage(0, 15, cec.OpSetStreamPath, 0x15, 0)},
		{"receiver input", cec.NewMessage(5, 15, cec.OpRoutingChange, 0x13, 0, 0x15, 0)},
		{"receiver route", cec.NewMessage(5, 15, cec.OpRoutingInformation, 0x15, 0)},
		{"another source", cec.ActiveSource(8, 0x1500)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, wire := wakingAfterStandby(t)
				wire.Send(tc.message)
				askForTheSource(wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)
			})
		})
	}
}

func TestDirectWakeStopsAnsweringWhenItLosesThePictureOrCommand(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *cecAPI)
	}{
		{"lost surface", func(_ *testing.T, api *cecAPI) { api.surface("media/screen", "") }},
		{"cancelled", func(_ *testing.T, api *cecAPI) {
			tv := sourceTV(true)
			tv.Status.Commands = &TelevisionCommands{}
			api.putTelevision(tv)
		}},
		{"failed wake", func(_ *testing.T, api *cecAPI) { time.Sleep(4 * cecPowerWindow) }},
		{"watch reopened", func(t *testing.T, api *cecAPI) {
			expireTVWatch(t, api)
			time.Sleep(3 * time.Second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, wire := wakingAfterStandby(t)
				tc.change(t, api)
				synctest.Wait()
				askForTheSource(wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)
			})
		})
	}
}

func TestDirectWakeAnswersAfterTheSourceWithdrew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := readyDirectSource(t, sourceTV(true))
		pickTheDisplay(wire)
		synctest.Wait()
		api.surface("media/screen", "")
		synctest.Wait()
		mustMatch(t, sentOf(wire, cec.OpInactiveSource), 1)
		startSlowWake(t, api, wire)
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)
		api.surface("media/screen", "full")
		synctest.Wait()
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 2)
	})
}

func TestDirectWakePresentAtStartupDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, wire := readyDirectSource(t, directWakeTV(true))
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 0)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
	})
}

func TestDirectWakeLeavesAnotherSourcesInputAloneAfterStandby(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := readyDirectSource(t, sourceTV(true))
		wire.Send(cec.ActiveSource(8, 0x1500))
		wire.Send(cec.Standby(0, 4))
		synctest.Wait()
		startSlowWake(t, api, wire)
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 0)
	})
}

func TestDirectWakeYieldsToTheTVAfterAnEarlyAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := wakingAfterStandby(t)
		before := len(wire.Sent())
		askForTheSource(wire)
		synctest.Wait()
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.ActiveSource(4, 0x1300)})

		wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0))
		askForTheSource(wire)
		reply := powerReply(t, api, "wake")
		mustMatch(t, reply.Result, "Failed")
		mustMatch(t, reply.Reason, reasonChosen)
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.ActiveSource(4, 0x1300)})
	})
}
