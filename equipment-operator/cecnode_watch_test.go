package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// The bookmark lets the reflector resume from the current version.
// Otherwise the fake can return 410 and force a new list.
func endWatch(t *testing.T, api *cecAPI, path string) {
	t.Helper()
	api.mutex.Lock()
	defer api.mutex.Unlock()
	for _, watcher := range api.watchers {
		if watcher.path == path {
			watcher.events <- api.bookmark(path, false)
			watcher.events <- ""
			return
		}
	}
	t.Fatalf("no watch of %s", path)
}

func TestDisplayWakeSurvivesAWatchResumingFromItsBookmark(t *testing.T) {
	for _, tc := range []struct{ kind, path string }{
		{"Television", televisionsPath},
		{"CECBus", cecBusesPath},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerOn))
				api := startDisplayWake(t, wire)
				api.waitUntil(t, "the first Active Source", func() bool { return len(claimsOf(wire)) == 1 })
				time.Sleep(cecWakeGuard / 2)
				endWatch(t, api, tc.path)
				synctest.Wait()
				mustMatch(t, api.watches[tc.path], 2)

				result := wakeResult(t, api)
				mustMatch(t, result.Result, "Sent")
				mustMatch(t, result.Reason, "Confirmed")
				mustMatch(t, len(claimsOf(wire)), 1)
			})
		})
	}
}

func TestDisplayWakeLogsAWatchGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		_, device := usbAdapter(wire)
		api, log := readyDisplay(t, device)
		api.putTelevision(directWakeTV(true))
		api.waitUntil(t, "the first Active Source", func() bool { return len(claimsOf(wire)) == 1 })
		expireTVWatch(t, api)
		time.Sleep(cecWakeGuard)
		synctest.Wait()
		mustMatch(t, len(linesWith(log, `stopping wake "wake"`)), 1)
		mustMatch(t, len(claimsOf(wire)), 1)
	})
}
