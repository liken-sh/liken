package main

import (
	"testing"
	"testing/synctest"
)

func TestDirectTVPowerRejectsAnUnwiredDisplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, lounge(""))
		api.scanned(t, "node-1")
		before := len(wire.Sent())
		tv := requestingPower("targeted", "On")
		tv.Status.Commands.Power.Display = new("acm-0001-receiver")

		api.putTelevision(tv)
		synctest.Wait()

		stored, _ := api.television("lounge")
		mustMatch(t, stored.powerResult().Reason, "UnknownDisplay")
		mustMatch(t, len(wire.Sent()), before)
		api.putTelevision(requestingPower("plain", "Read"))
		mustMatch(t, powerReply(t, api, "plain").Power, "Standby")
	})
}
