package wiim

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func TestTheWiiMReportsItsControlsBeforeTheFirstRead(t *testing.T) {
	client := NewClient("amp.example", nil)
	mustMatch(t, client.Capabilities(), equipment.Capabilities{
		Standby:    false,
		Inputs:     []string{"line-in", "bluetooth", "optical", "hdmi", "usb", "udisk", "wifi"},
		SoundModes: []string{},
		Volume:     equipment.VolumeRange{Max: 100, Step: 1},
	})
}

func TestTheRouteMustNameAWiiMInputAndNoSoundMode(t *testing.T) {
	t.Parallel()
	client := NewClient("amp.example", nil)
	mustMatch(t, client.ValidateRoute("", ""), "")
	mustMatch(t, client.ValidateRoute("hdmi", ""), "")
	mustMatch(t, client.ValidateRoute("unknown", ""), "InvalidInput")
	mustMatch(t, client.ValidateRoute("optical", "DIRECT"), "UnsupportedSoundMode")
}

func TestTheRouteNeedsAnInputFromTheLatestPlayerRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		client := amp.client(nil)
		mustMatch(t, client.MainRouteRead(true, false, false), false)
		client.poll(t.Context())
		mustMatch(t, client.MainRouteRead(true, true, false), true)
		mustMatch(t, client.MainRouteRead(false, false, true), false)

		amp.mutex.Lock()
		amp.broken = map[string]bool{playerCommand: true}
		amp.mutex.Unlock()
		client.poll(t.Context())
		mustMatch(t, client.State().Zones[equipment.MainZone].Input, "optical")
		mustMatch(t, client.MainRouteRead(true, false, false), true)
		mustMatch(t, client.MainRouteRead(false, true, false), false)
	})
}

func TestTheRouteDistinguishesIdleFromAMissingMode(t *testing.T) {
	for _, test := range []struct {
		name, reply string
		read        bool
	}{
		{"idle", `{"mode":"0"}`, true},
		{"missing", `{"vol":"20"}`, false},
		{"invalid", `{"mode":"?"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				amp := startFakeAmp(t)
				amp.answers[playerCommand] = test.reply
				client := amp.client(nil)
				client.poll(t.Context())
				mustMatch(t, client.MainRouteRead(true, true, false), test.read)
			})
		})
	}
}

func TestACanceledRouteSendsNoInputCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := amp.client(nil).SetInputContext(ctx, equipment.MainZone, "optical")

		mustMatch(t, errors.Is(err, context.Canceled), true)
		mustMatch(t, amp.sent(), []string(nil))
	})
}

func TestACanceledRouteStopsWaitingForTheAmp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := make(chan struct{})
		defer close(release)
		amp.onRead = func(string) {
			cancel()
			select {
			case <-release:
			case <-time.After(time.Second):
			}
		}
		start := time.Now()

		err := amp.client(nil).SetInputContext(ctx, equipment.MainZone, "optical")

		mustMatch(t, errors.Is(err, context.Canceled), true)
		mustMatch(t, time.Since(start), time.Duration(0))
		mustMatch(t, amp.sent(), []string{"setPlayerCmd:switchmode:optical"})
	})
}

func TestAnInputChangeReachesTheListenerAlongsideAVolumeChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeAmp(t)
		var fields []string
		client := amp.client(func(event equipment.Event) {
			fields = append(fields, event.Field)
		})
		client.poll(t.Context())
		fields = nil
		amp.answer(playerCommand, `{"mode":"49","vol":"45","mute":"0"}`)

		client.poll(t.Context())

		mustMatch(t, slices.Contains(fields, equipment.EventInput), true)
		mustMatch(t, slices.Contains(fields, equipment.EventVolume), true)
	})
}
