package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func TestDirectRoutePowerEditDuringWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, operator, receiver := silentPowerOn(t)
		receiver.Spec.Power = equipment.PowerStandby
		receiver.Metadata.Generation++
		passWith(t, api, operator, receiver)
		fake.volunteer("PWON")
		time.Sleep(sessionPowerWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"PWSTANDBY"})
	})
}

func TestDirectRouteReversesUnconfirmedPower(t *testing.T) {
	for _, c := range []struct {
		name, power, fields, first, second string
		target                             equipment.Power
		declare                            bool
	}{
		{"route off while waking", "PWSTANDBY", `"power":"On","input":"GAME"`, "PWON", "PWSTANDBY", equipment.PowerStandby, false},
		{"route off", "PWSTANDBY", `"power":"On"`, "PWON", "PWSTANDBY", equipment.PowerStandby, false},
		{"route on", "PWON", `"power":"Standby"`, "PWSTANDBY", "PWON", equipment.PowerOn, false},
		{"declare standby", "PWSTANDBY", `"power":"On"`, "PWON", "PWSTANDBY", equipment.PowerStandby, true},
		{"declare on", "PWON", `"power":"Standby"`, "PWSTANDBY", "PWON", equipment.PowerOn, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				fake.power = c.power
				fake.ignorePowerOn()
				receiver := directReceiver(fake)
				api, operator, _ := reachedController(t, receiver)
				first := directRoute(t, receiver, "first", c.fields, time.Now())
				passWith(t, api, operator, first)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string{c.first})
				next := oppositePower(t, first, c.target, c.declare)
				passWith(t, api, operator, next)
				synctest.Wait()
				fake.volunteer(c.first, c.second)
				passWith(t, api, operator, next)
				time.Sleep(sessionPowerWait)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string{c.second})
			})
		})
	}
}

func oppositePower(t *testing.T, receiver Receiver, target equipment.Power, declare bool) Receiver {
	t.Helper()
	if declare {
		receiver.Metadata.Generation++
		receiver.Spec.Power = target
		return receiver
	}
	return directRoute(t, receiver, "second", `"power":"`+string(target)+`"`, time.Now())
}

func TestDirectRouteReversesInputBeforeTheNextReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		receiver := directAmp(amp)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "first", `"input":"hdmi"`, time.Now()))
		synctest.Wait()
		passWith(t, api, operator, directRoute(t, receiver, "second", `"input":"optical"`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, amp.sent(), []string{"setPlayerCmd:switchmode:hdmi", "setPlayerCmd:switchmode:optical"})
	})
}

func (f *fakeWiim) changeSource(mode int, muted bool) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.mode, f.muted = mode, muted
}

func TestDirectRouteLeavesManualInputAfterCombinedReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		receiver := directAmp(amp)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "first", `"input":"hdmi"`, time.Now()))
		synctest.Wait()
		amp.changeSource(49, true)
		time.Sleep(11 * time.Second)
		amp.changeSource(43, false)
		time.Sleep(11 * time.Second)
		passWith(t, api, operator, directRoute(t, receiver, "next", `"input":"optical"`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Result, "Unchanged")
		mustDeepEqual(t, amp.sent(), []string{"setPlayerCmd:switchmode:hdmi"})
	})
}

func TestDirectRouteRefusedByDriver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		amp.unread = map[string]bool{"setPlayerCmd:switchmode:hdmi": true}
		receiver := directAmp(amp)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "first", `"input":"hdmi"`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, api.lastRouteResult(t), ReceiverCommandResult{ID: "first", Result: "Failed", Reason: "DeviceRefused"})
		passWith(t, api, operator, directRoute(t, receiver, "next", `"input":"optical"`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Result, "Unchanged")
		mustDeepEqual(t, amp.sent(), []string(nil))
	})
}

func TestDirectRouteReversesInputWithoutAnHTTPReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		amp.holdInput = make(chan struct{})
		defer close(amp.holdInput)
		receiver := directAmp(amp)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "first", `"input":"hdmi"`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, amp.sent(), []string{"setPlayerCmd:switchmode:hdmi"})
		began := time.Now()
		passWith(t, api, operator, directRoute(t, receiver, "second", `"input":"optical"`, time.Now()))
		synctest.Wait()
		mustMatch(t, time.Since(began), time.Duration(0))
		mustDeepEqual(t, amp.sent(), []string{"setPlayerCmd:switchmode:hdmi", "setPlayerCmd:switchmode:optical"})
	})
}
