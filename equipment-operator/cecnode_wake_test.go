package main

// The node workload acts only on a wake that arrives while it runs, so
// each test starts the node workload first and then wakes the room.
// cecnode_television_test.go has the TV fixtures.

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

// askForTheSource sends a broadcast Request Active Source from the TV.
func askForTheSource(wire *cectest.Bus) {
	wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpRequestActiveSource))
}

// pickTheDisplay sends the Set Stream Path that the TV sends when a
// person selects node-1's Display input in its menu.
func pickTheDisplay(wire *cectest.Bus) {
	wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x13, 0x00))
}

var throughReceiver = []TelevisionDisplay{
	{Name: "acm-0001-receiver", PhysicalAddress: "1.3.0.0", Via: &EquipmentRef{Kind: "Receiver", Name: "den"}},
}

func wakeThroughReceiver(api *cecAPI) {
	tv := directWakeTV(true)
	tv.Status.Displays = throughReceiver
	api.surface("media/screen", "full")
	api.putTelevision(tv)
}

func wakeResult(t *testing.T, api *cecAPI) TelevisionPowerResult {
	t.Helper()
	tv := api.waitForTelevisionWithin(t, "lounge", cecWakeFresh+cecWakeGuard+cecSystemAudioWait+testTimeout, func(tv Television) bool {
		r := tv.powerResult()
		return r != nil && r.ID == "wake" && r.Result != "Started"
	})
	return *tv.powerResult()
}

func startDisplayWake(t *testing.T, wire *cectest.Bus) *cecAPI {
	t.Helper()
	api := controlling(t, wire, sourceTV(false))
	api.scanned(t, "node-1")
	api.surface("media/screen", "full")
	api.putTelevision(directWakeTV(true))
	return api
}

// streamer claims the input after another device sends Active Source.
// It repeats the claim up to grabs times after the given delay.
func streamer(grabs int, after time.Duration) cectest.Peer {
	return cectest.Peer{Logical: 8, Physical: 0x1500, PrimaryType: 4, OSDName: "Player", Power: cec.PowerOn, Grabs: grabs, GrabAfter: after}
}

// claimsOf returns the Active Source messages that the adapters sent,
// in order, in the form the log uses.
func claimsOf(wire *cectest.Bus) []string {
	var claims []string
	for _, message := range wire.Sent() {
		if opcode, _ := message.Opcode(); opcode == cec.OpActiveSource && !message.IsPoll() {
			claims = append(claims, message.String())
		}
	}
	return claims
}

func TestTheWakeTakesTheInputBackFromAPlayer(t *testing.T) {
	for _, c := range []struct {
		name           string
		grabs          int
		claims         []string
		result, reason string
	}{
		{"a player that claims once", 1, []string{"4->f 82 13 00", "4->f 82 13 00"}, "Sent", "Confirmed"},
		{"a player that always claims", 10, []string{"4->f 82 13 00", "4->f 82 13 00", "4->f 82 13 00"}, "Failed", "SourceTaken"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				wire.Add(streamer(c.grabs, 5*time.Millisecond))
				api := startDisplayWake(t, wire)
				reply := wakeResult(t, api)
				mustMatch(t, reply.Result, c.result)
				mustMatch(t, reply.Reason, c.reason)
				mustDeepEqual(t, claimsOf(wire), c.claims)
				mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
			})
		})
	}
}

func TestAClaimAfterTheGuardIsLeftAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		wire.Add(streamer(1, 2*cecWakeGuard))
		api := startDisplayWake(t, wire)
		mustMatch(t, wakeResult(t, api).Reason, "Confirmed")
		time.Sleep(3 * cecWakeGuard)
		api.nudge()
		time.Sleep(cecWakeGuard)
		mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
		entry, _ := api.entry("den", "node-1")
		mustMatch(t, entry.ActiveSource, "1.5.0.0")
	})
}

func TestAnotherAdaptersClaimEndsTheGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := startCECAPI(t)
		_, device := usbAdapter(wire)
		api.putDisplay(sourceName, "node-1", "1.3.0.0")
		api.putBus(controlBus("den", CECBusAdapter{Machine: "node-1", Display: sourceName}, CECBusAdapter{Machine: "node-2", Display: "bnq-0002-monitor"}))
		other := scannedEntry("node-2", 8)
		other.ReportedAt = timestamp(time.Now())
		mustSucceed(t, ApplyCECAdapterStatus(api.client, "den", "node-2", &other))
		api.putTelevision(sourceTV(false))
		startNode(t, api, "node-1", device)
		api.scanned(t, "node-1")
		wakeThroughReceiver(api)
		api.waitUntil(t, "the first Active Source", func() bool { return len(claimsOf(wire)) == 1 })
		wire.Send(cec.ActiveSource(8, 0x1400))
		mustMatch(t, wakeResult(t, api).Reason, "Superseded")
		mustMatch(t, len(claimsOf(wire)), 1)
		mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
	})
}

func TestTheActiveSourceReachesTheTelevision(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := startDisplayWake(t, wire)
		mustMatch(t, wakeResult(t, api).Result, "Sent")
		api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.ActiveSource == "1.3.0.0" })
		passes(t, api, 1)
		television, _ := api.television("lounge")
		mustMatch(t, television.Status.ActiveSource, "1.3.0.0")
		mustMatch(t, television.Status.ActiveDisplay, "acm-0001-receiver")

		wire.Send(cec.ActiveSource(8, 0x1500))

		api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.ActiveSource == "1.5.0.0" })
		passes(t, api, 1)
		television, _ = api.television("lounge")
		mustMatch(t, television.Status.ActiveSource, "1.5.0.0")
		mustMatch(t, television.Status.ActiveDisplay, "")
	})
}

func TestAListeningAdapterReportsTheActiveSource(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		api := startCECAPI(t)
		wire := fakeCECBus()
		_, device := usbAdapter(wire)
		api.putBus(CECBus{Metadata: ObjectMeta{Name: "den"}, Spec: CECBusSpec{Mode: CECListen, Adapters: []CECBusAdapter{{Machine: "node-1"}}}})
		startNode(t, api, "node-1", device)
		api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.State == AdapterListening })

		wire.Send(cec.ActiveSource(8, 0x1500))

		api.waitForEntry(t, "den", "node-1", func(entry CECAdapterStatus) bool { return entry.ActiveSource == "1.5.0.0" })
	})
}
