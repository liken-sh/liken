package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func directReceiver(fake *fakeDenon) Receiver {
	receiver := testReceiver("theater", fake.address())
	receiver.Metadata.UID = "receiver-a"
	receiver.Metadata.ResourceVersion = "1"
	receiver.Spec.Volume = &ReceiverVolume{Max: 69.5}
	return receiver
}

func directVolume(t *testing.T, receiver Receiver, id, fields string, at time.Time) Receiver {
	t.Helper()
	patch := fmt.Sprintf(`{"commands":{"volume":{"id":%q,"at":%q,%s}}}`, id, at.UTC().Format(time.RFC3339Nano), fields)
	mustSucceed(t, json.Unmarshal([]byte(patch), &receiver.Status))
	return receiver
}

func TestDirectVolumeWithoutSession(t *testing.T) {
	for _, c := range []struct {
		name, fields string
		muted        bool
		want         []string
	}{
		{"leave mute on", `"level":49.5`, true, []string{"MV495"}},
		{"turn mute on", `"mute":true`, false, []string{"MUON"}},
		{"turn mute off", `"mute":false`, true, []string{"MUOFF"}},
		{"both", `"level":0,"mute":false`, true, []string{"MV00", "MUOFF"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				fake.setMute(c.muted)
				receiver := directReceiver(fake)
				api, controller, _ := reachedController(t, receiver)
				passWith(t, api, controller, directVolume(t, receiver, "press", c.fields, time.Now()))
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), c.want)
			})
		})
	}
}

// The sender reads the latest command and writes the result conditionally.
// Return the whole object as the API server does after a status patch.
func (a *fakeAPI) serveReceiverVolume(w http.ResponseWriter, name string, patch *Receiver) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for i, receiver := range a.list.Items {
		if receiver.Metadata.Name != name {
			continue
		}
		if patch != nil {
			if patch.Metadata.UID != receiver.Metadata.UID || patch.Metadata.ResourceVersion != receiver.Metadata.ResourceVersion {
				w.WriteHeader(http.StatusConflict)
				return
			}
			results := *patch.Status.Results
			if previous := receiver.Status.Results; previous != nil {
				if results.Route == nil {
					results.Route = previous.Route
				}
				if results.Volume == nil {
					results.Volume = previous.Volume
				}
			}
			receiver.Status.Results = &results
			version, _ := strconv.Atoi(receiver.Metadata.ResourceVersion)
			receiver.Metadata.ResourceVersion = strconv.Itoa(version + 1)
			a.list.Items = slices.Clone(a.list.Items)
			a.list.Items[i] = receiver
		}
		_ = json.NewEncoder(w).Encode(receiver)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (a *fakeAPI) lastVolumeResult(t *testing.T) ReceiverCommandResult {
	t.Helper()
	a.mutex.Lock()
	defer a.mutex.Unlock()
	status := a.list.Items[0].Status
	if status.Results == nil || status.Results.Volume == nil {
		t.Fatal("the Receiver has no volume result")
	}
	return *status.Results.Volume
}

func TestDirectVolumeRejected(t *testing.T) {
	for _, c := range []struct {
		name, fields string
		age          time.Duration
		reason       string
	}{
		{"expired", `"mute":true`, 5 * time.Second, "Expired"},
		{"future", `"level":39`, -time.Second, "Expired"},
		{"above ceiling", `"level":70,"mute":true`, 0, "AboveMaximum"},
		{"between steps", `"level":40.1`, 0, "InvalidLevel"},
		{"no value", `"level":null`, 0, "InvalidCommand"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				receiver := directReceiver(fake)
				api, controller, _ := reachedController(t, receiver)
				passWith(t, api, controller, directVolume(t, receiver, "press", c.fields, time.Now().Add(-c.age)))
				synctest.Wait()
				mustDeepEqual(t, api.lastVolumeResult(t), ReceiverCommandResult{ID: "press", Result: "Rejected", Reason: c.reason})
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

func TestDirectVolumeNeverReplaysAfterKnobChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		press := directVolume(t, receiver, "press", `"level":42`, time.Now())
		passWith(t, api, controller, press)
		fake.waitForCommands(t, "MV42")
		synctest.Wait()
		mustMatch(t, api.lastVolumeResult(t).Result, "Sent")
		fake.turnKnob(86)
		passWith(t, api, controller, press)
		controller.stopAll()
		synctest.Wait()
		next, restarted, _ := reachedController(t, press)
		passWith(t, next, restarted, press)
		fake.refuseEveryCommand(t, quietPeriod)
	})
}

func TestVolumeCommandsShareOneQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		first := askingVolume(receiver, 44, askAt(1))
		passWith(t, api, controller, first)
		fake.waitForCommands(t, "MV44")
		second := askingVolume(first, 42, askAt(2))
		passWith(t, api, controller, second)
		third := directVolume(t, second, "direct", `"level":41`, time.Now())
		passWith(t, api, controller, third)
		mustDeepEqual(t, volumeCommands(fake.waitForCommands(t, "MV41")), []string{"MV41"})
	})
}

func TestVolumeSessionWinsSimultaneousPresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		api, controller, _ := reachedController(t, receiver)
		both := askingVolume(directVolume(t, receiver, "direct", `"mute":true`, time.Now()), 44, askAt(1))
		passWith(t, api, controller, both)
		synctest.Wait()
		passWith(t, api, controller, both)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"MV44"})
	})
}

func TestDirectVolumeReplacement(t *testing.T) {
	for _, change := range []string{"address", "uid"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old, next := startFakeDenon(t), startFakeDenon(t)
				receiver := directReceiver(old)
				api, controller, _ := reachedController(t, receiver)
				old.holdEchoes()
				first := directVolume(t, receiver, "first", `"level":42`, time.Now())
				passWith(t, api, controller, first)
				old.waitForCommands(t, "MV42")
				pending := directVolume(t, receiver, "second", `"level":41`, time.Now())
				passWith(t, api, controller, pending)
				replacement := directVolume(t, receiver, "third", `"level":40`, time.Now())
				replaceVolumeDevice(&replacement, change, next)
				passWith(t, api, controller, replacement)
				time.Sleep(2 * time.Second)
				passWith(t, api, controller, replacement)
				synctest.Wait()
				mustDeepEqual(t, setCommands(old), []string(nil))
				mustDeepEqual(t, setCommands(next), []string(nil))
			})
		})
	}
}

func replaceVolumeDevice(receiver *Receiver, change string, next *fakeDenon) {
	if change == "uid" {
		receiver.Metadata.UID = "receiver-b"
		return
	}
	receiver.Spec.Denon = &DenonProtocol{Address: next.address()}
	receiver.Metadata.Generation++
}

func TestDirectVolumeExpiresWhilePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		passWith(t, api, controller, directVolume(t, receiver, "first", `"level":42`, time.Now()))
		fake.waitForCommands(t, "MV42")
		passWith(t, api, controller, directVolume(t, receiver, "second", `"mute":true`, time.Now().Add(-4500*time.Millisecond)))
		time.Sleep(pendingVolumeWait)
		synctest.Wait()
		mustMatch(t, api.lastVolumeResult(t).Reason, "Expired")
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func directAmp(amp *fakeWiim) Receiver {
	receiver := wiimReceiver("theater", "FF98F2F78136CE45A780D8A1")
	receiver.Spec.Wiim.Address = amp.address
	receiver.Metadata.UID = "amp-a"
	receiver.Metadata.ResourceVersion = "1"
	return receiver
}

func TestDirectVolumeOnWiim(t *testing.T) {
	for _, c := range []struct {
		fields, result, reason string
		want                   []string
	}{
		{`"level":43`, "Sent", "CommandSent", []string{"setPlayerCmd:vol:43"}},
		{`"level":43.5`, "Rejected", "InvalidLevel", nil},
		{`"level":71`, "Rejected", "AboveMaximum", nil},
		{`"mute":true`, "Sent", "CommandSent", []string{"setPlayerCmd:mute:1"}},
	} {
		t.Run(c.fields, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				amp := startFakeWiim(t)
				receiver := directAmp(amp)
				api, controller, _ := reachedController(t, receiver)
				passWith(t, api, controller, directVolume(t, receiver, "amp", c.fields, time.Now()))
				synctest.Wait()
				mustDeepEqual(t, api.lastVolumeResult(t), ReceiverCommandResult{ID: "amp", Result: c.result, Reason: c.reason})
				mustDeepEqual(t, amp.sent(), c.want)
			})
		})
	}
}

func TestExpiredVolumePreservesPendingSessionPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"}
		api, controller, _ := reachedController(t, receiver)
		fake.holdEchoes()
		passWith(t, api, controller, askingVolume(receiver, 44, askAt(1)))
		fake.waitForCommands(t, "MV44")
		next := askingVolume(receiver, 42, askAt(2))
		passWith(t, api, controller, next)
		passWith(t, api, controller, directVolume(t, next, "expired", `"mute":true`, time.Now().Add(-time.Minute)))
		mustDeepEqual(t, volumeCommands(fake.waitForCommands(t, "MV42")), []string{"MV42"})
	})
}

func TestDirectVolumeWhileDisconnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		fake.dropConnections()
		synctest.Wait()
		passWith(t, api, controller, directVolume(t, receiver, "press", `"mute":true`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastVolumeResult(t).Reason, "Unreachable")
		time.Sleep(time.Second * 3)
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}

func TestDirectVolumeAlreadySet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		api, controller, _ := reachedController(t, receiver)
		passWith(t, api, controller, directVolume(t, receiver, "same", `"level":50,"mute":false`, time.Now()))
		synctest.Wait()
		mustMatch(t, api.lastVolumeResult(t).Result, "Unchanged")
		mustDeepEqual(t, setCommands(fake), []string(nil))
	})
}
