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

func TestDirectVolumeLostAuthorityBeforeUnmute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.setMute(true)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		passWith(t, api, controller, directVolume(t, receiver, "pair", `"level":40,"mute":false`, time.Now()))
		fake.waitForCommands(t, "MV40")
		synctest.Wait()
		api.setReceivers(directVolume(t, receiver, "new", `"mute":true`, time.Now()))
		fake.turnKnob(80)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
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

func TestSessionVolumeSupersedesDirectWhileStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		api, controller, _ := reachedController(t, receiver)
		api.volumeGate = make(chan struct{})
		direct := directVolume(t, receiver, "press", `"level":42`, time.Now())
		passWith(t, api, controller, direct)
		synctest.Wait()
		passWith(t, api, controller, askingVolume(direct, 41, askAt(1)))
		close(api.volumeGate)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV41"})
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
