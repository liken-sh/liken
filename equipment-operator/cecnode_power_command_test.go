package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

func requestingPower(id, power string) Television {
	tv := lounge("")
	tv.Status.Commands = &TelevisionCommands{Power: &TelevisionPowerCommand{
		ID: id, At: time.Now().Format(time.RFC3339Nano), Power: power,
	}}
	return tv
}

func powerReply(t *testing.T, api *cecAPI, id string) TelevisionPowerResult {
	t.Helper()
	tv := api.waitForTelevisionWithin(t, "lounge", cecPowerWindow*cecPowerSends+testTimeout, func(tv Television) bool {
		reply := tv.powerResult()
		return reply != nil && reply.ID == id && reply.Result != "Started"
	})
	return *tv.powerResult()
}

func TestDirectTVPower(t *testing.T) {
	for _, c := range []struct {
		power                    cec.PowerStatus
		command, result, reading string
		frames                   []cec.Message
	}{
		{cec.PowerStandby, "On", "Sent", "On", []cec.Message{cec.GiveDevicePowerStatus(4, 0), cec.ImageViewOn(4, 0), cec.GiveDevicePowerStatus(4, 0)}},
		{cec.PowerOn, "Standby", "Sent", "Standby", []cec.Message{cec.GiveDevicePowerStatus(4, 0), cec.Standby(4, 0), cec.GiveDevicePowerStatus(4, 0)}},
		{cec.PowerOn, "On", "Unchanged", "On", []cec.Message{cec.GiveDevicePowerStatus(4, 0)}},
		{cec.PowerToOn, "Read", "Sent", "ToOn", []cec.Message{cec.GiveDevicePowerStatus(4, 0)}},
	} {
		t.Run(c.command+" from "+c.power.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(c.power))
				api := controlling(t, wire, lounge(""))
				api.scanned(t, "node-1")
				before := len(wire.Sent())

				api.putTelevision(requestingPower("one", c.command))

				mustMatch(t, powerReply(t, api, "one"), TelevisionPowerResult{ID: "one", Result: c.result, Reason: "Confirmed", Power: c.reading})
				api.nudge()
				time.Sleep(4 * cecPowerWindow)
				mustDeepEqual(t, wire.Sent()[before:], c.frames)
				tv, _ := api.television("lounge")
				mustMatch(t, tv.Status.PowerGeneration, int64(0))
			})
		})
	}
}

func TestDirectTVReadAfterAMissedReplyDoesNotReuseTheLastReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		api.putTelevision(requestingPower("first", "Read"))
		mustMatch(t, powerReply(t, api, "first").Power, "On")
		wire.Add(cectest.Peer{Logical: cec.AddressTV, Mute: true})

		api.putTelevision(requestingPower("second", "Read"))

		mustMatch(t, powerReply(t, api, "second"), TelevisionPowerResult{ID: "second", Result: "Failed", Reason: "NoReply"})
	})
}

func TestDirectTVPowerRejections(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		change       func(*Television)
	}{
		{"expired", "Expired", func(tv *Television) { tv.powerCommand().At = time.Now().Add(-5 * time.Second).Format(time.RFC3339Nano) }},
		{"future", "Expired", func(tv *Television) { tv.powerCommand().At = time.Now().Add(time.Second).Format(time.RFC3339Nano) }},
		{"invalid time", "InvalidCommand", func(tv *Television) { tv.powerCommand().At = "never" }},
		{"invalid request", "InvalidCommand", func(tv *Television) { tv.powerCommand().Power = "Toggle" }},
		{"sleeping session", "SessionPresent", func(tv *Television) { tv.Status.Session = &TelevisionSession{Player: "media/den"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := fakeCECBus()
				api := controlling(t, wire, lounge(""))
				api.scanned(t, "node-1")
				before := len(wire.Sent())
				tv := requestingPower("one", "On")
				c.change(&tv)

				api.putTelevision(tv)

				mustMatch(t, powerReply(t, api, "one"), TelevisionPowerResult{ID: "one", Result: "Rejected", Reason: c.reason})
				mustMatch(t, len(wire.Sent()), before)
			})
		})
	}
}

func TestDirectTVPowerLeavesSpecPowerAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		tv := requestingPower("pending", "Standby")
		tv.Spec.Power = TelevisionOn
		api.putTelevision(tv)
		mustMatch(t, powerReply(t, api, "pending").Reason, "PowerPending")
		appliedAt(t, api, "lounge", 2)
		mustMatch(t, sentOf(wire, cec.OpStandby), 0)

		tv = requestingPower("later", "Standby")
		tv.Spec.Power = TelevisionOn
		api.putTelevision(tv)

		mustMatch(t, powerReply(t, api, "later").Power, "Standby")
		time.Sleep(4 * cecPowerWindow)
		after, _ := api.television("lounge")
		mustMatch(t, after.Status.PowerGeneration, int64(2))
		mustMatch(t, sentOf(wire, cec.OpStandby), 1)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
	})
}

func TestDirectTVPowerWaitsBeyondTheStartDeadlineAndStopsAfterThreeAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(stubbornTV())
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")

		api.putTelevision(requestingPower("one", "On"))

		mustMatch(t, powerReply(t, api, "one"), TelevisionPowerResult{ID: "one", Result: "Failed", Reason: "Unconfirmed", Power: "Standby"})
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 3)
	})
}
