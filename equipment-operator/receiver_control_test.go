package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func switchReceiver(t *testing.T, api *fakeAPI, operator *controller, r Receiver, mode string) Receiver {
	t.Helper()
	r.Metadata.Generation++
	r.Spec.ControlMode = mode
	passWith(t, api, operator, r)
	r.Status.ReceiverStatus = api.waitForStatus(t, func(s ReceiverStatus) bool {
		ready := conditionOf(s.Conditions, "ControlReady")
		return ready.Status == ConditionTrue && ready.ObservedGeneration == r.Metadata.Generation && conditionOf(s.Conditions, "Reachable").Status == ConditionTrue
	})
	waitForFirstRead(t, operator)
	return r
}

func TestReceiverControlChangesSilently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.power = "PWSTANDBY"
		r := directReceiver(fake)
		api, operator, _ := reachedController(t, r)
		r.Spec.Power = "On"
		r = switchReceiver(t, api, operator, r, "Hold")
		mustMatch(t, r.Status.ControlMode, "Hold")
		r = directRoute(t, r, "held", `"power":"On"`, time.Now())
		r.Status.Session = &ReceiverSession{Player: "media/den", Input: "GAME", Awake: true}
		r = askingVolume(r, 40, askAt(1))
		passWith(t, api, operator, r)
		r = switchReceiver(t, api, operator, r, "Direct")
		mustMatch(t, r.Status.ControlMode, "Direct")
		passWith(t, api, operator, askingVolume(r, 45, askAt(2)))
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		r = directRoute(t, r, "new", `"power":"On"`, time.Now())
		passWith(t, api, operator, r)
		fake.waitForCommands(t, "PWON")
		r = switchReceiver(t, api, operator, r, "Hold")
		r = switchReceiver(t, api, operator, r, "")
		mustMatch(t, r.Status.ControlMode, "Legacy")
		passWith(t, api, operator, r)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		passWith(t, api, operator, askingVolume(r, 41, askAt(3)))
		fake.waitForCommands(t, "MV41")
	})
}

func TestReceiverDoesNotSendVolumeAfterHoldEvenBeforeWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		r := directReceiver(fake)
		api, operator, _ := reachedController(t, r)
		api.volumeGate = make(chan struct{})
		r = directVolume(t, r, "held", `"level":45`, time.Now())
		passWith(t, api, operator, r)
		synctest.Wait()
		r.Spec.ControlMode = "Hold"
		r.Metadata.Generation++
		api.setReceivers(r)
		close(api.volumeGate)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestReceiverWatchGapTakesANewBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		r := directReceiver(fake)
		api, operator, _ := reachedController(t, r)
		operator.receivers.reopened.Add(1)
		r = directRoute(t, r, "gap", `"power":"On"`, time.Now())
		r = directVolume(t, r, "gap", `"mute":true`, time.Now())
		passWith(t, api, operator, r)
		passWith(t, api, operator, r)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		passWith(t, api, operator, directRoute(t, r, "fresh", `"power":"On"`, time.Now()))
		fake.waitForCommands(t, "PWON")
	})
}

func TestAReplacedReceiverCannotAcknowledgeControlForItsSuccessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := directReceiver(startFakeDenon(t))
		api, operator, _ := reachedController(t, r)
		r = switchReceiver(t, api, operator, r, holdMode)
		synctest.Wait()
		writes := api.writeCount()
		r.Metadata.UID = "receiver-b"
		api.setReceivers(r)
		stale := operator.units[r.Metadata.Name]
		stale.written = false
		stale.write()
		mustMatch(t, api.writeCount(), writes)
	})
}
