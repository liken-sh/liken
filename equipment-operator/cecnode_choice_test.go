package main

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// Hold a live Display read while a message arrives from the TV.
func (a *cecAPI) delayPicture(check int) func() {
	gate := make(chan struct{})
	var calls atomic.Int32
	a.mutex.Lock()
	a.displayRead = func() {
		if calls.Add(1) == int32(check) {
			select {
			case <-gate:
			case <-time.After(2 * time.Second):
			}
		}
	}
	a.mutex.Unlock()
	return func() { close(gate) }
}

func TestTVChoiceDuringPictureCheckStopsTheClaim(t *testing.T) {
	for _, tc := range []struct {
		name        string
		read, views int
		change      cec.Message
	}{
		{"during preflight", 2, 0, cec.ActiveSource(0, 0)},
		{"between frames", 3, 1, cec.Standby(0, 4)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := controlling(t, wire, sourceTV(true))
				api.scanned(t, "node-1")
				api.surface("media/screen", "full")
				synctest.Wait()
				release := api.delayPicture(tc.read)
				api.putTelevision(directWakeTV(true))
				synctest.Wait()
				wire.Send(tc.change)
				synctest.Wait()
				release()
				time.Sleep(cecWakeGuard + testTimeout)
				mustMatch(t, powerReply(t, api, "wake").Reason, reasonChosen)
				mustMatch(t, sentOf(wire, cec.OpImageViewOn), tc.views)
				mustMatch(t, sentOf(wire, cec.OpActiveSource), 0)
			})
		})
	}
}

func TestShowExpiresDuringPictureCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		tv := sourceTV(true)
		api := controlling(t, wire, tv)
		api.scanned(t, "node-1")
		api.surface("media/screen", "full")
		synctest.Wait()
		release := api.delayPicture(1)
		show := showRequest(sourceName)
		show.At = time.Now().Add(-4900 * time.Millisecond).Format(time.RFC3339Nano)
		tv.Status.Commands = &TelevisionCommands{Show: show}
		api.putTelevision(tv)
		time.Sleep(200 * time.Millisecond)
		release()
		mustMatch(t, showReply(t, api).Reason, "Expired")
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
	})
}

func TestADelayedScreenWakeYieldsToTheNextTVChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		pickTheDisplay(wire)
		api.waitForTelevision(t, "lounge", func(tv Television) bool { return tv.Status.Requests[sourceName].Action == "Wake" })
		wire.Send(cec.ActiveSource(0, 0))
		synctest.Wait()
		api.surface("media/screen", "full")
		tv := directWakeTV(true)
		api.putTelevision(tv)
		time.Sleep(cecWakeGuard + testTimeout)
		mustMatch(t, powerReply(t, api, "wake").Reason, reasonChosen)
		mustMatch(t, len(claimsOf(wire)), 0)
		tv.Status.Commands = &TelevisionCommands{Show: showRequest(sourceName)}
		api.putTelevision(tv)
		mustMatch(t, showReply(t, api).Result, "Sent")
		mustMatch(t, len(claimsOf(wire)), 1)
	})
}

func TestTVChoiceDuringReclaimStopsTheGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(true))
		api.scanned(t, "node-1")
		api.surface("media/screen", "full")
		api.putTelevision(directWakeTV(true))
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 1)
		release := api.delayPicture(1)
		wire.Send(cec.ActiveSource(8, 0x2200))
		time.Sleep(cecWakeSettle)
		wire.Send(cec.Standby(0, 4))
		synctest.Wait()
		release()
		time.Sleep(cecWakeGuard + testTimeout)
		mustMatch(t, powerReply(t, api, "wake").Reason, reasonChosen)
		mustMatch(t, len(claimsOf(wire)), 1)
	})
}
