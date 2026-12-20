package main

import (
	"github.com/liken-sh/liken/equipment-operator/cec"
	"testing"
	"testing/synctest"
	"time"
)

func tvMode(t *testing.T, api *cecAPI, mode string, want ConditionStatus) Television {
	t.Helper()
	return api.waitForTelevision(t, "lounge", func(tv Television) bool {
		cond := conditionOf(tv.Status.Conditions, "ControlReady")
		return cond.Status == want && cond.ObservedGeneration == tv.Metadata.Generation && (want != ConditionTrue || tv.Status.ControlMode == mode)
	})
}

func TestTelevisionHandoffInterruptsWakeAndAdoptsLegacySilently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, wire := directWakeInProgress(t)
		before := len(wire.Sent())
		runEventedLoop(t, api)
		tv := lounge("On")
		tv.Spec.ControlMode = "Hold"
		api.putTelevision(tv)
		held := tvMode(t, api, "Hold", ConditionTrue)
		mustMatch(t, held.Status.PowerGeneration, held.Metadata.Generation)
		wire.Send(cec.GiveDevicePowerStatus(0, 4))
		tv.Status.Commands = requestingPower("staged", "On").Status.Commands
		api.putTelevision(tv)
		synctest.Wait()
		tv.Spec.ControlMode = "Direct"
		api.putTelevision(tv)
		tvMode(t, api, "Direct", ConditionTrue)
		time.Sleep(4 * cecPowerWindow)
		mustMatch(t, len(wire.Sent()), before)
		tv.Spec.ControlMode = "Hold"
		api.putTelevision(tv)
		tvMode(t, api, "Hold", ConditionTrue)
		r := wiredReceiver("amp", "node-1", sourceName)
		r.Spec.ControlMode = "Hold"
		r.Status.Session = &ReceiverSession{Player: "media/den", Input: "MPLAY", Awake: true}
		api.putReceiver(r)
		api.waitForTelevision(t, "lounge", func(tv Television) bool { return tv.Status.Session != nil && tv.Status.Session.Player == "media/den" })
		tv.Spec.ControlMode = ""
		api.putTelevision(tv)
		restored := tvMode(t, api, "Legacy", ConditionTrue)
		mustMatch(t, restored.Status.Session.WokeAt, "")
		mustMatch(t, restored.Status.Session.Awake, true)
		time.Sleep(4 * cecPowerWindow)
		mustMatch(t, len(wire.Sent()), before)
		pickTheDisplay(wire)
		synctest.Wait()
		mustMatch(t, sentOf(wire, cec.OpActiveSource), 1)
	})
}

func TestTelevisionWaitsForEveryAdapter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		runEventedLoop(t, api)
		bus, _ := api.bus("den")
		bus.Spec.Adapters = append(bus.Spec.Adapters, CECBusAdapter{Machine: "node-2", Display: "other"})
		api.putBus(bus)
		tv := lounge("")
		tv.Spec.ControlMode = "Hold"
		api.putTelevision(tv)
		tvMode(t, api, "Hold", ConditionFalse)
		api.putDisplay("other", "node-2", "1.4.0.0")
		_, device := usbAdapter(wire)
		startNode(t, api, "node-2", device)
		ready := tvMode(t, api, "Hold", ConditionTrue)
		mustMatch(t, len(ready.Status.Adapters), 2)
		api.removePod("node-2")
		tvMode(t, api, "Hold", ConditionFalse)
	})
}

func TestAStaleHandoffCannotRemoveANewerSession(t *testing.T) {
	for _, replace := range []bool{true, false} {
		t.Run(map[bool]string{true: "new UID", false: "new session"}[replace], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api := startCECAPI(t)
				tv := lounge("")
				tv.Spec.ControlMode = directMode
				tv.Status.Session = &TelevisionSession{Player: "media/old"}
				api.putTelevision(tv)
				stale, err := freshTelevision(api.client, "lounge")
				mustSucceed(t, err)
				if replace {
					api.removeTelevision("lounge")
				}
				tv.Status.Session = &TelevisionSession{Player: "media/new"}
				api.putTelevision(tv)
				ctl := &cecBusController{client: api.client}
				_, err = ctl.stageControl(stale, televisionDerived{}, nil)
				mustFail(t, err)
				held, _ := api.television("lounge")
				mustDeepEqual(t, held.Status.Session, tv.Status.Session)
			})
		})
	}
}

func TestBackupAdapterAcknowledgesControlWithoutClaimingTheDisplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		runEventedLoop(t, api)
		bus, _ := api.bus("den")
		bus.Spec.Adapters = append(bus.Spec.Adapters, CECBusAdapter{Machine: "node-2", Display: sourceName})
		api.putBus(bus)
		_, device := usbAdapter(wire)
		startNode(t, api, "node-2", device)
		tv := lounge("")
		tv.Spec.ControlMode = holdMode
		api.putTelevision(tv)
		tvMode(t, api, holdMode, ConditionTrue)
		tv.Spec.ControlMode = directMode
		api.putTelevision(tv)
		tvMode(t, api, directMode, ConditionTrue)
		mustMatch(t, len(claimsOf(wire)), 0)
	})
}
