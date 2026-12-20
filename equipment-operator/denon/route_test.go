package denon

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func TestRouteWordsFitOneSetCommand(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, input, mode, reason string
	}{
		{"power alone", "", "", ""},
		{"input and mode", "CBL/SAT", "DOLBY DIGITAL", ""},
		{"mode only", "", "DTS NEO:6", ""},
		{"quick select", "", "QUICK2", "InvalidSoundMode"},
		{"quick select memory", "", "qUiCk1 MEMORY", "InvalidSoundMode"},
		{"query", "?", "", "InvalidInput"},
		{"second command", "MPLAY\rPWON", "", "InvalidInput"},
		{"long input", strings.Repeat("A", 64), "", "InvalidInput"},
		{"padded mode", "", "DIRECT ", "InvalidSoundMode"},
		{"non-ASCII", "", "STÉRÉO", "InvalidSoundMode"},
		{"line break", "", "MOVIE\n", "InvalidSoundMode"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := NewClient("receiver.example", nil)
			mustMatch(t, client.ValidateRoute(test.input, test.mode), test.reason)
		})
	}
}

func TestTheMainRouteNeedsReportsFromTheNewConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := startHarness(t)
		drainQueries(t, h)
		synctest.Wait()
		mustMatch(t, h.client.MainRouteRead(true, true, true), true)
		h.receiver.mutex.Lock()
		h.receiver.send("ZMON")
		h.receiver.input, h.receiver.soundMode = "", ""
		h.receiver.mutex.Unlock()
		synctest.Wait()

		h.receiver.dropConnections()
		waitForField(t, h.events, equipment.EventReachable)
		mustMatch(t, h.client.MainRouteRead(true, false, false), false)
		drainQueries(t, h)
		synctest.Wait()
		mustMatch(t, h.client.State().Reachable, equipment.ConditionTrue)
		mustMatch(t, h.client.MainRouteRead(true, false, false), false)
		mustMatch(t, h.client.MainRouteRead(false, true, false), false)
		mustMatch(t, h.client.MainRouteRead(false, false, true), false)

		h.receiver.mutex.Lock()
		h.receiver.send("ZMOFF")
		h.receiver.send("SIMPLAY")
		h.receiver.send("MSDIRECT")
		h.receiver.mutex.Unlock()
		synctest.Wait()
		mustMatch(t, h.client.MainRouteRead(true, true, true), true)
	})
}

func TestACanceledRouteQueuesNoInputCommand(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := startHarness(t)
		drainQueries(t, h)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := h.client.SetInputContext(ctx, equipment.MainZone, "GAME")

		mustMatch(t, err, context.Canceled)
		mustSucceed(t, h.client.SetInput(equipment.MainZone, "TV"))
		mustMatch(t, h.receiver.waitForCommand(t), "SITV")
	})
}
