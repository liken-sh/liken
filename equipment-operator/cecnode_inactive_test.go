package main

import (
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

// inactiveOf returns the Inactive Source messages that the adapters sent.
func inactiveOf(wire *cectest.Bus) []string {
	var sent []string
	for _, message := range wire.Sent() {
		if opcode, _ := message.Opcode(); opcode == cec.OpInactiveSource {
			sent = append(sent, message.String())
		}
	}
	return sent
}

func TestStoppingTheAdapterLeavesThePictureAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := startCECAPI(t)
		api.putTelevision(sourceTV(true))
		_, stop, done := joinedNode(t, api, wire)
		api.surface("media/screen", "full")
		synctest.Wait()
		pickTheDisplay(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)
		stop()
		waitForExit(t, done)
		mustDeepEqual(t, inactiveOf(wire), []string(nil))
	})
}
