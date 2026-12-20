package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func silentPowerOn(t *testing.T) (*fakeDenon, *fakeAPI, *controller, Receiver) {
	t.Helper()
	fake := startFakeDenon(t)
	fake.ignorePowerOn()
	receiver := directReceiver(fake)
	api, operator, _ := reachedController(t, receiver)
	route := directRoute(t, receiver, "start", `"power":"On","input":"GAME","soundMode":"STEREO"`, time.Now())
	passWith(t, api, operator, route)
	synctest.Wait()
	mustDeepEqual(t, setCommands(fake), []string{"PWON"})
	mustMatch(t, api.lastRouteResult(t).Result, "Started")
	return fake, api, operator, route
}

func TestDirectRoutePowerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, _, _ := silentPowerOn(t)
		time.Sleep(sessionPowerWait - time.Millisecond)
		mustDeepEqual(t, setCommands(fake), []string(nil))
		time.Sleep(time.Millisecond)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"SIGAME", "MSSTEREO"})
		mustMatch(t, api.lastRouteResult(t).Result, "Sent")
	})
}

func TestDirectRouteSupersededBeforePowerReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, operator, receiver := silentPowerOn(t)
		replacement := directRoute(t, receiver, "next", `"power":"On","input":"TV"`, time.Now())
		passWith(t, api, operator, replacement)
		synctest.Wait()
		fake.volunteer("PWON")
		time.Sleep(sessionPowerWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"PWON", "SITV"})
		mustDeepEqual(t, api.lastRouteResult(t), ReceiverCommandResult{ID: "next", Result: "Sent", Reason: "CommandSent"})
	})
}

func TestDirectRoutePowerWaitLosesOwnership(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Receiver)
	}{
		{"new session", func(r *Receiver) { r.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"} }},
		{"replaced", func(r *Receiver) { r.Metadata.UID = "different" }},
		{"command cleared", func(r *Receiver) { r.Status.Commands = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, api, operator, receiver := silentPowerOn(t)
				c.change(&receiver)
				passWith(t, api, operator, receiver)
				time.Sleep(sessionPowerWait)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

func TestDirectRouteChecksAgainBeforeInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, _, receiver := silentPowerOn(t)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		receiver.Status.Results = &ReceiverResults{Route: &ReceiverCommandResult{ID: "start", Result: "Started"}}
		// The session can arrive at the API server before its watch event.
		api.setReceivers(receiver)
		fake.volunteer("PWON")
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.lastRouteResult(t).Reason, "Interrupted")
	})
}

func TestDirectRoutePowerWaitEndsOnDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, _, _ := silentPowerOn(t)
		fake.dropConnections()
		time.Sleep(sessionPowerWait)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string(nil))
		mustMatch(t, api.lastRouteResult(t).Reason, "Interrupted")
	})
}

func TestDirectRouteDoesNotBlockVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, api, operator, receiver := silentPowerOn(t)
		started := api.lastRouteResult(t)
		receiver.Status.Results = &ReceiverResults{Route: &started}
		next := directVolume(t, receiver, "start", `"level":44`, time.Now())
		passWith(t, api, operator, next)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV44"})
		mustMatch(t, api.lastRouteResult(t).Result, "Started")
		fake.volunteer("PWON")
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"SIGAME", "MSSTEREO"})
		mustMatch(t, api.lastVolumeResult(t).Result, "Sent")
		mustMatch(t, api.lastRouteResult(t).Result, "Sent")
	})
}

func TestDirectRouteFutureAtArrivalCannotBecomeValid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, operator, _ := reachedController(t, receiver)
		api.volumeGate = make(chan struct{})
		passWith(t, api, operator, directRoute(t, receiver, "future", `"power":"On"`, time.Now().Add(50*time.Millisecond)))
		synctest.Wait()
		time.Sleep(100 * time.Millisecond)
		close(api.volumeGate)
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Reason, "Expired")
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestDirectRouteRejectionSurvivesAnotherPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		api, operator, _ := reachedController(t, receiver)
		api.volumeGate = make(chan struct{})
		passWith(t, api, operator, directRoute(t, receiver, "held", `"power":"On"`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Result, "Started")
		mustSucceed(t, operator.pass(t.Context()))
		close(api.volumeGate)
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Reason, "SessionPresent")
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestDirectRouteNeedsCurrentInputBeforeSwitching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		amp := startFakeWiim(t)
		amp.unread = map[string]bool{"getPlayerStatus": true}
		receiver := directAmp(amp)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "missing", `"input":"hdmi"`, time.Now()))
		time.Sleep(5 * time.Second)
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Reason, "Unreachable")
		mustDeepEqual(t, amp.sent(), []string(nil))
	})
}

func TestDirectRouteWaitsForPowerReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		fake.power = ""
		receiver := directReceiver(fake)
		api, operator, _ := reachedController(t, receiver)
		passWith(t, api, operator, directRoute(t, receiver, "wake", `"power":"On","input":"GAME"`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Result, "Started")
		mustDeepEqual(t, setCommands(fake), []string(nil))
		fake.volunteer("PWON")
		synctest.Wait()
		mustMatch(t, api.lastRouteResult(t).Result, "Sent")
		mustDeepEqual(t, setCommands(fake), []string{"SIGAME"})
	})
}
