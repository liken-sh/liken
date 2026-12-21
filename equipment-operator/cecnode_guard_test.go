package main

// After the wake's first Active Source, the adapter guards the input.
// When a person picks another source on the TV or the receiver, the
// guard ends and the adapter sends no more Active Source. An Active
// Source from a streaming player that woke with the room is not a
// person's choice, so the guard takes the input back from the player.

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

func TestAPersonsChoiceEndsTheGuard(t *testing.T) {
	cases := []struct {
		name   string
		after  time.Duration
		choice []cec.Message
	}{
		{"the TV picks the player's input in its menu", cecBootGrace, []cec.Message{
			cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0x00),
			cec.ActiveSource(8, 0x1500),
		}},
		{"a person switches the receiver's front panel", 0, []cec.Message{
			cec.NewMessage(5, cec.AddressBroadcast, cec.OpRoutingChange, 0x13, 0x00, 0x15, 0x00),
			cec.ActiveSource(8, 0x1500),
		}},
		{"the TV switches to its own tuner or apps", 0, []cec.Message{
			cec.ActiveSource(cec.AddressTV, 0x0000),
		}},
	}
	t.Parallel()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				api.waitUntil(t, "the wake's Active Source", func() bool { return len(claimsOf(wire)) == 1 })
				time.Sleep(c.after)

				for _, message := range c.choice {
					wire.Send(message)
				}

				mustMatch(t, wakeResult(t, api).Reason, reasonChosen)
				mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
			})
		})
	}
}

// A TV that has just come on can switch input by itself, or because a
// streaming player that woke with it asked, and it sends the same Set
// Stream Path that its menu sends. So for cecBootGrace after the wake's
// first Active Source, a Set Stream Path is not a person's choice.
func TestASetStreamPathWhileTheTVBootsKeepsTheGuard(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                  string
		pathAfter, replyAfter time.Duration
	}{
		{"the player answers immediately", 0, 0},
		{"the player answers after the grace period", 7900 * time.Millisecond, 2120 * time.Millisecond},
		{"the grace period ends while the guard waits to reclaim", 7900 * time.Millisecond, time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)

				time.Sleep(c.pathAfter)
				wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0x00))
				time.Sleep(c.replyAfter)
				wire.Send(cec.ActiveSource(8, 0x1500))

				mustMatch(t, wakeResult(t, api).Reason, reasonConfirmed)
				mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00", "4->f 82 13 00"})
			})
		})
	}
}

func TestAPlayerCannotUndoAChoiceWhileTheGuardWaitsToReclaim(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		choice cec.Message
	}{
		{"another input", cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x16, 0x00)},
		{"standby", cec.Standby(cec.AddressTV, 4)},
		{"the TV's own apps", cec.ActiveSource(cec.AddressTV, 0)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)

				time.Sleep(7900 * time.Millisecond)
				wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0x00))
				time.Sleep(time.Second)
				wire.Send(cec.ActiveSource(8, 0x1500))
				time.Sleep(1300 * time.Millisecond)
				wire.Send(c.choice)
				time.Sleep(100 * time.Millisecond)
				wire.Send(cec.ActiveSource(8, 0x1500))

				mustMatch(t, wakeResult(t, api).Reason, reasonChosen)
				mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
			})
		})
	}
}

func TestAStartupPathCannotUndoAChoiceWhileTheGuardWaitsToReclaim(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		choice cec.Message
	}{
		{"standby", cec.Standby(cec.AddressTV, 4)},
		{"receiver input", cec.NewMessage(5, cec.AddressBroadcast, cec.OpRoutingChange, 0x13, 0x00, 0x16, 0x00)},
		{"the TV's own apps", cec.ActiveSource(cec.AddressTV, 0)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)

				time.Sleep(4 * time.Second)
				wire.Send(cec.ActiveSource(8, 0x1500))
				time.Sleep(200 * time.Millisecond)
				wire.Send(c.choice)
				time.Sleep(100 * time.Millisecond)
				wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x15, 0x00))

				mustMatch(t, wakeResult(t, api).Reason, reasonChosen)
				mustMatch(t, sentOf(wire, cec.OpImageViewOn), 1)
				mustMatch(t, len(claimsOf(wire)), 1)
			})
		})
	}
}

func TestChoosingTheDisplayAgainKeepsTheGuard(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		after  time.Duration
		choice cec.Message
	}{
		{"during boot", 4 * time.Second, cec.NewMessage(5, cec.AddressBroadcast, cec.OpRoutingChange, 0x13, 0x00, 0x16, 0x00)},
		{"after boot", cecBootGrace, cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x16, 0x00)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				synctest.Wait()
				mustMatch(t, len(claimsOf(wire)), 1)

				time.Sleep(c.after)
				wire.Send(cec.ActiveSource(8, 0x1500))
				time.Sleep(100 * time.Millisecond)
				wire.Send(c.choice)
				time.Sleep(100 * time.Millisecond)
				pickTheDisplay(wire)

				mustMatch(t, wakeResult(t, api).Reason, reasonConfirmed)
				mustMatch(t, len(claimsOf(wire)), 2)
			})
		})
	}
}

func TestTheGuardIgnoresChoicesBeforeTheWake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		wire.Send(cec.ActiveSource(cec.AddressTV, 0))
		synctest.Wait()
		api.surface("media/screen", "full")
		api.putTelevision(directWakeTV(true))
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)

		wire.Send(cec.ActiveSource(8, 0x1500))

		mustMatch(t, wakeResult(t, api).Reason, reasonConfirmed)
		mustMatch(t, len(claimsOf(wire)), 2)
	})
}

// The adapter replies to a Set Stream Path for its own Display with
// Active Source.
func TestARouteToTheDisplayKeepsTheGuard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := startDisplayWake(t, wire)
		api.waitUntil(t, "the wake's Active Source", func() bool { return len(claimsOf(wire)) == 1 })

		wire.Send(cec.NewMessage(cec.AddressTV, cec.AddressBroadcast, cec.OpSetStreamPath, 0x13, 0x00))

		mustMatch(t, wakeResult(t, api).Reason, reasonConfirmed)
		mustMatch(t, len(claimsOf(wire)), 2)
	})
}

// A switch sends Routing Information when it comes out of standby or
// replies to a Routing Change (HDMI-CEC 1.3a, CEC 13.2.2). The route it
// reports can date from before the room woke, so it is not a person's
// choice.
func TestRoutingInformationKeepsTheGuard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := startDisplayWake(t, wire)
		api.waitUntil(t, "the wake's Active Source", func() bool { return len(claimsOf(wire)) == 1 })

		wire.Send(cec.NewMessage(5, cec.AddressBroadcast, cec.OpRoutingInformation, 0x15, 0x00))
		wire.Send(cec.ActiveSource(8, 0x1500))

		mustMatch(t, wakeResult(t, api).Reason, reasonConfirmed)
		mustMatch(t, len(claimsOf(wire)), 2)
	})
}
