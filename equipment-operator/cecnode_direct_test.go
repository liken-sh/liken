package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
	"github.com/liken-sh/liken/equipment-operator/cec/cectest"
)

const sourceName = "acm-0001-receiver"

func sourceTV(ready bool) Television {
	tv := lounge("")
	tv.Status.Displays = []TelevisionDisplay{{Name: sourceName, PhysicalAddress: "1.3.0.0"}}
	tv.Status.Sources = map[string]TelevisionSource{sourceName: {Ready: ready, Claim: "media/screen"}}
	return tv
}

func (a *cecAPI) surface(claim, region string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.displays[sourceName].Status.Surfaces = []DisplaySurface{{Claim: claim, Region: region}}
	a.changedIn(displaysPath)
}

func TestIndependentSourceSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		tv := sourceTV(false)
		api := controlling(t, wire, tv)
		api.scanned(t, "node-1")
		pickTheDisplay(wire)
		request := api.waitForTelevision(t, "lounge", func(tv Television) bool { return tv.Status.Requests[sourceName].Action == "Wake" }).Status.Requests[sourceName]
		mustMatch(t, request.Cause, "SetStreamPath")
		mustMatch(t, request.ID == "", false)
		tv = sourceTV(true)
		tv.Status.Commands = requestingPower("wake", "On").Status.Commands
		tv.Status.Commands.Power.Display = new(sourceName)
		api.putTelevision(tv)
		api.surface("media/other", "full")
		time.Sleep(6 * time.Second)
		mustMatch(t, len(claimsOf(wire)), 0)
		api.surface("media/screen", "full")
		time.Sleep(cecWakeGuard + testTimeout)
		mustMatch(t, powerReply(t, api, "wake").Result, "Sent")
		mustDeepEqual(t, claimsOf(wire), []string{"4->f 82 13 00"})
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
		wire.Send(cec.Standby(0, 4))
		sleep := api.waitForTelevision(t, "lounge", func(tv Television) bool { return tv.Status.Requests[sourceName].Action == "Sleep" }).Status.Requests[sourceName]
		mustMatch(t, sleep.Cause, "Standby")
		mustMatch(t, sleep.ID == request.ID, false)
	})
}

func TestIndependentShowAndWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		tv := sourceTV(true)
		api := controlling(t, wire, tv)
		api.scanned(t, "node-1")
		api.surface("media/screen", "full")
		synctest.Wait()
		before := len(wire.Sent())
		tv.Status.Commands = &TelevisionCommands{Show: &TelevisionShowCommand{ID: "home", At: time.Now().Format(time.RFC3339Nano), Display: sourceName}}
		api.putTelevision(tv)
		api.waitForTelevision(t, "lounge", func(tv Television) bool {
			return tv.Status.Results != nil && tv.Status.Results.Show != nil && tv.Status.Results.Show.Result == "Sent"
		})
		api.surface("media/screen", "")
		synctest.Wait()
		api.nudge()
		synctest.Wait()
		mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.ImageViewOn(4, 0), cec.ActiveSource(4, 0x1300), cec.InactiveSource(4, 0x1300)})
	})
}

func directWakeTV(ready bool) Television {
	tv := sourceTV(ready)
	tv.Status.Commands = requestingPower("wake", "On").Status.Commands
	tv.Status.Commands.Power.Display = new(sourceName)
	return tv
}

func TestDirectWakeDoesNotTakeAChosenInputWhileTheTVAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := fakeCECBus()
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		slow := televisionTV(cec.PowerStandby)
		slow.Slow = 400 * time.Millisecond
		wire.Add(slow)
		api.putTelevision(directWakeTV(false))
		synctest.Wait()
		wire.Send(cec.ActiveSource(0, 0))
		time.Sleep(time.Second)
		mustMatch(t, sentOf(wire, cec.OpImageViewOn), 0)
	})
}

func TestDirectWakeYieldsBeforeReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		api.putTelevision(directWakeTV(false))
		synctest.Wait()
		wire.Send(cec.ActiveSource(0, 0))
		synctest.Wait()
		mustMatch(t, powerReply(t, api, "wake").Reason, reasonChosen)
		mustMatch(t, len(claimsOf(wire)), 0)
	})
}

func TestDirectWakeExpiresWaitingForThePicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		api.putTelevision(directWakeTV(false))
		time.Sleep(cecWakeFresh + time.Second)
		mustMatch(t, powerReply(t, api, "wake").Reason, reasonTooLate)
		mustMatch(t, len(claimsOf(wire)), 0)
	})
}

func TestOnlyTheActiveReadySourceAnswersAndStandbyReplacesWithdrawal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithTV(televisionTV(cec.PowerOn))
		api := controlling(t, wire, sourceTV(true))
		api.scanned(t, "node-1")
		api.surface("media/screen", "full")
		synctest.Wait()
		mustMatch(t, reportedPower(t, api, wire), cec.PowerOn)
		// A switch can route a whole branch without selecting this source.
		wire.Send(cec.NewMessage(cec.AddressAudioSystem, cec.AddressBroadcast, cec.OpRoutingInformation, 0x10, 0x00))
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 0)
		pickTheDisplay(wire)
		synctest.Wait()
		askForTheSource(wire)
		synctest.Wait()
		mustMatch(t, len(claimsOf(wire)), 2)
		tv := sourceTV(false)
		tv.Status.Commands = requestingPower("off", "Standby").Status.Commands
		api.putTelevision(tv)
		mustMatch(t, powerReply(t, api, "off").Result, "Sent")
		mustMatch(t, sentOf(wire, cec.OpInactiveSource), 0)
		mustMatch(t, reportedPower(t, api, wire), cec.PowerStandby)
	})
}

func showRequest(display string) *TelevisionShowCommand {
	return &TelevisionShowCommand{ID: "home", At: time.Now().Format(time.RFC3339Nano), Display: display}
}

func showReply(t *testing.T, api *cecAPI) TelevisionPowerResult {
	t.Helper()
	tv := api.waitForTelevision(t, "lounge", func(tv Television) bool {
		return tv.Status.Results != nil && tv.Status.Results.Show != nil && tv.Status.Results.Show.Result != "Started"
	})
	return *tv.Status.Results.Show
}

func TestIndependentShowRejectsUnavailableSources(t *testing.T) {
	for _, c := range []struct {
		name, display, reason string
		age                   time.Duration
	}{
		{"unwired", "unknown", "UnknownDisplay", 0},
		{"no picture", sourceName, "SourceNotReady", 0},
		{"expired", sourceName, "Expired", 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := fakeCECBus()
				tv := sourceTV(true)
				api := controlling(t, wire, tv)
				api.scanned(t, "node-1")
				before := len(wire.Sent())
				show := showRequest(c.display)
				show.At = time.Now().Add(-c.age).Format(time.RFC3339Nano)
				tv.Status.Commands = &TelevisionCommands{Show: show}
				api.putTelevision(tv)
				mustMatch(t, showReply(t, api), TelevisionPowerResult{ID: "home", Result: "Rejected", Reason: c.reason})
				mustMatch(t, len(wire.Sent()), before)
			})
		})
	}
}

func TestDirectWakeThroughAReceiverIgnoresShowUntilTheGuardEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithAudioSystem(cec.SystemAudioOff, cectest.AudioBroadcast)
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		tv := directWakeTV(true)
		tv.Status.Displays = throughReceiver
		api.putTelevision(tv)
		time.Sleep(3 * time.Second)
		mustMatch(t, len(claimsOf(wire)), 0)
		api.surface("media/screen", "full")
		synctest.Wait()
		tv.Status.Commands = &TelevisionCommands{Power: tv.powerCommand(), Show: showRequest(sourceName)}
		api.putTelevision(tv)
		mustMatch(t, showReply(t, api), TelevisionPowerResult{ID: "home", Result: "Unchanged", Reason: "Waking"})
		time.Sleep(cecWakeGuard + time.Second)
		mustMatch(t, powerReply(t, api, "wake").Result, "Sent")
		mustMatch(t, len(claimsOf(wire)), 1)
		mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 1)
	})
}

func TestClearingAWakeDuringTheGuardCancelsAudio(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithAudioSystem(cec.SystemAudioOff, cectest.AudioBroadcast)
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		tv := directWakeTV(true)
		tv.Status.Displays = throughReceiver
		api.surface("media/screen", "full")
		api.putTelevision(tv)
		time.Sleep(3 * time.Second)
		mustMatch(t, len(claimsOf(wire)), 1)
		tv.Status.Commands = &TelevisionCommands{}
		api.putTelevision(tv)
		time.Sleep(cecWakeGuard + time.Second)
		mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
	})
}

func TestDirectWakeLeavesATVThatWentDarkAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := busWithAudioSystem(cec.SystemAudioOff, cectest.AudioBroadcast)
		api := controlling(t, wire, sourceTV(false))
		api.scanned(t, "node-1")
		tv := directWakeTV(true)
		tv.Status.Displays = throughReceiver
		api.surface("media/screen", "full")
		api.putTelevision(tv)
		time.Sleep(3 * time.Second)
		wire.Add(televisionTV(cec.PowerStandby))
		time.Sleep(cecWakeGuard + time.Second)
		mustMatch(t, sentOf(wire, cec.OpSystemAudioModeRequest), 0)
		reply := powerReply(t, api, "wake")
		mustMatch(t, reply.Result, "Failed")
		mustMatch(t, reply.Power, "Standby")
	})
}
