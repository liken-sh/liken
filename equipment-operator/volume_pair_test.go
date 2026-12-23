package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestDirectVolumeAwaitsLevelBeforeUnmute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.setMute(true)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":40,"mute":false`, time.Now()))
		fake.waitForCommands(t, "MV40")
		time.Sleep(pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.lastVolumeResult(t).Reason, "LevelUnconfirmed")
	})
}

// A newer command takes over the second half of a pair, so the older one
// does not unmute.
func TestDirectVolumeLeavesTheUnmuteToANewerCommand(t *testing.T) {
	for _, c := range []struct {
		name string
		next func(*testing.T, Receiver) Receiver
		want []string
	}{
		{"mute", func(t *testing.T, r Receiver) Receiver {
			return directVolume(t, r, "new", `"level":null,"mute":true`, time.Now())
		}, nil},
		{"another muted press", func(t *testing.T, r Receiver) Receiver {
			return directVolume(t, r, "new", `"level":39,"mute":false`, time.Now())
		}, []string{"MV39", "MUOFF"}},
		{"withdrawn", func(_ *testing.T, r Receiver) Receiver {
			r.Status.Commands = nil
			return r
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				fake.setMute(true)
				receiver := directReceiver(fake)
				api, controller, _ := reachedController(t, receiver)
				fake.holdEchoes()
				pair := directVolume(t, receiver, "pair", `"level":40,"mute":false`, time.Now())
				passWith(t, api, controller, pair)
				fake.waitForCommands(t, "MV40")
				synctest.Wait()
				passWith(t, api, controller, c.next(t, receiver))
				fake.resumeEchoes()
				fake.turnKnob(80)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), c.want)
			})
		})
	}
}

// A pair that needs only its first half is done when the receiver
// matches, even if the client has moved on.
func TestDirectVolumePairDoneAfterItsFirstHalf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":40,"mute":false`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV40"})
		mustDeepEqual(t, api.lastVolumeResult(t), ReceiverCommandResult{ID: "pair", Result: "Sent", Reason: "CommandSent"})
	})
}

func TestDirectVolumeRequiresFreshLevelAfterReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.setMute(true)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.mutex.Lock()
		fake.omitVolume = true
		fake.mutex.Unlock()
		fake.dropConnections()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":50,"mute":false`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.lastVolumeResult(t).Reason, "Unreachable")
	})
}

func TestDirectVolumeRefusalLeavesAmpMuted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		amp.muted = true
		amp.unread = map[string]bool{"setPlayerCmd:vol:40": true}
		receiver := directAmp(amp)
		api, controller, _ := reachedController(t, receiver)
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":40,"mute":false`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, amp.sent(), []string(nil))
		mustMatch(t, api.lastVolumeResult(t).Reason, "DriverError")
	})
}

// A slow result write must not hold back the next command. The memo is
// off, because a goroutine that waits for its lock stops the clock.
func TestNewVolumeIsSentWhileTheLastResultIsWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		synctest.Wait()
		api.client.versions = objectVersions{}
		api.volumeGate = make(chan struct{})
		first := directVolume(t, receiver, "press", `"level":42`, time.Now())
		passWith(t, api, controller, first)
		mustMatch(t, api.lastVolumeResult(t).ID, "press")
		passWith(t, api, controller, directVolume(t, first, "next", `"level":41`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV42", "MV41"})
		close(api.volumeGate)
		mustMatch(t, api.lastVolumeResult(t).ID, "next")
	})
}

func TestDirectVolumeMutesBeforeChangingLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":60,"mute":true`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MUON", "MV60"})
		mustMatch(t, api.lastVolumeResult(t).Result, "Sent")
	})
}

func TestDirectVolumeSilentMuteHoldsBackLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":60,"mute":true`, time.Now()))
		time.Sleep(pendingVolumeWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MUON"})
		mustMatch(t, api.lastVolumeResult(t).Reason, "MuteUnconfirmed")
	})
}

// The first answered identity query restores reachability. Playback
// can still be the value the device reported before losing power.
func TestDirectVolumeWiimLostPlayback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		amp.muted = true
		receiver := directAmp(amp)
		api, controller, _ := reachedController(t, receiver)

		amp.skipRead("getStatusEx")
		time.Sleep(time.Minute)
		api.waitForStatus(t, func(status ReceiverStatus) bool { return !connected(status) })
		amp.skipRead("getPlayerStatus")
		time.Sleep(time.Minute)
		api.waitForStatus(t, connected)
		passWith(t, api, controller, directVolume(t, receiver, "stale", `"level":60,"mute":true`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, amp.sent(), []string(nil))
		mustMatch(t, api.lastVolumeResult(t).Reason, "Unreachable")

		amp.skipRead("")
		time.Sleep(11 * time.Second)
		passWith(t, api, controller, directVolume(t, receiver, "fresh", `"level":60,"mute":true`, time.Now()))
		synctest.Wait()
		mustDeepEqual(t, amp.sent(), []string{"setPlayerCmd:mute:1", "setPlayerCmd:vol:60"})
	})
}

func (amp *fakeWiim) skipRead(command string) {
	amp.mutex.Lock()
	defer amp.mutex.Unlock()
	amp.muted = false
	amp.unread = map[string]bool{command: true}
}
