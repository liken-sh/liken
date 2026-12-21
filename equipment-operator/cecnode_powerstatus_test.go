package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

// reportedPower sends Give Device Power Status from the TV to the
// adapter at logical address 4, and returns the status in the adapter's
// Report Power Status reply.
func reportedPower(t *testing.T, api *cecAPI, wire *cectest.Bus) cec.PowerStatus {
	t.Helper()
	before := len(wire.Sent())
	wire.Send(cec.GiveDevicePowerStatus(cec.AddressTV, 4))
	var report cec.Message
	api.waitUntil(t, "the adapter's Report Power Status", func() bool {
		for _, message := range wire.Sent()[before:] {
			if opcode, _ := message.Opcode(); opcode == cec.OpReportPowerStatus && message.From == 4 {
				report = message
				return true
			}
		}
		return false
	})
	return cec.PowerStatus(report.Operands()[0])
}

func TestTheAdapterReportsItsPowerFromTheSource(t *testing.T) {
	cases := []struct {
		name  string
		room  func(t *testing.T, wire *cectest.Bus) *cecAPI
		power cec.PowerStatus
	}{
		{"no source", func(t *testing.T, wire *cectest.Bus) *cecAPI {
			api := controlling(t, wire, lounge(""))
			api.scanned(t, "node-1")
			return api
		}, cec.PowerStandby},
		{"a source that sleeps", func(t *testing.T, wire *cectest.Bus) *cecAPI {
			api := controlling(t, wire, sourceTV(false))
			api.scanned(t, "node-1")
			return api
		}, cec.PowerStandby},
		{"an awake source", func(t *testing.T, wire *cectest.Bus) *cecAPI {
			api := controlling(t, wire, sourceTV(true))
			api.scanned(t, "node-1")
			api.surface("media/screen", "full")
			synctest.Wait()
			return api
		}, cec.PowerOn},
		{"a TV that picked the Display of a sleeping source", func(t *testing.T, wire *cectest.Bus) *cecAPI {
			api := controlling(t, wire, sourceTV(false))
			api.scanned(t, "node-1")
			pickTheDisplay(wire)
			time.Sleep(quietPeriod)
			return api
		}, cec.PowerToOn},
	}
	t.Parallel()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := c.room(t, wire)

				mustMatch(t, reportedPower(t, api, wire), c.power)
			})
		})
	}
}

func TestAReplacementTelevisionStartsWithoutAPendingWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		pickTheDisplay(wire)
		synctest.Wait()
		mustMatch(t, reportedPower(t, api, wire), cec.PowerToOn)
		// A watch can report the replacement without an intervening deletion.
		api.mutex.Lock()
		api.store(sourceTV(false))
		api.changed()
		api.mutex.Unlock()
		synctest.Wait()
		mustMatch(t, reportedPower(t, api, wire), cec.PowerStandby)
	})
}
