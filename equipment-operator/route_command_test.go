package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

func directRoute(t *testing.T, receiver Receiver, id, fields string, at time.Time) Receiver {
	t.Helper()
	patch := fmt.Sprintf(`{"route":{"id":%q,"at":%q,%s}}`, id, at.UTC().Format(time.RFC3339Nano), fields)
	commands := &ReceiverCommands{}
	mustSucceed(t, json.Unmarshal([]byte(patch), commands))
	receiver.Status.Commands = commands
	return receiver
}

func (a *fakeAPI) lastRouteResult(t *testing.T) ReceiverCommandResult {
	t.Helper()
	a.mutex.Lock()
	defer a.mutex.Unlock()
	status := a.list.Items[0].Status
	if status.Results == nil || status.Results.Route == nil {
		t.Fatal("the Receiver has no route result")
	}
	return *status.Results.Route
}

func TestDirectRoute(t *testing.T) {
	for _, c := range []struct {
		name, power, fields, result, reason string
		want                                []string
	}{
		{"wake", "PWSTANDBY", `"power":"On","input":"GAME","soundMode":"STEREO"`, "Sent", "CommandSent", []string{"PWON", "SIGAME", "MSSTEREO"}},
		{"already awake", "PWON", `"power":"On","input":"MPLAY","soundMode":"STEREO"`, "Sent", "CommandSent", []string{"MSSTEREO"}},
		{"mode alone", "PWON", `"soundMode":"STEREO"`, "Sent", "CommandSent", []string{"MSSTEREO"}},
		{"same mode family", "PWON", `"soundMode":"DOLBY DIGITAL"`, "Unchanged", "AlreadySet", nil},
		{"standby", "PWON", `"power":"Standby"`, "Sent", "CommandSent", []string{"PWSTANDBY"}},
		{"already asleep", "PWSTANDBY", `"power":"Standby"`, "Unchanged", "AlreadySet", nil},
		{"leave sleeping", "PWSTANDBY", `"input":"GAME","soundMode":"STEREO"`, "Unchanged", "ReceiverOff", nil},
		{"leave same input", "PWON", `"input":"MPLAY","soundMode":"STEREO"`, "Unchanged", "AlreadySet", nil},
		{"switch input", "PWON", `"input":"GAME","soundMode":"STEREO"`, "Sent", "CommandSent", []string{"SIGAME", "MSSTEREO"}},
		{"invalid combination", "PWON", `"power":"Standby","input":"GAME"`, "Rejected", "InvalidCommand", nil},
		{"malformed input", "PWSTANDBY", `"power":"On","input":"GAME\r"`, "Rejected", "InvalidInput", nil},
		{"malformed mode", "PWSTANDBY", `"power":"On","soundMode":"STEREO\r"`, "Rejected", "InvalidSoundMode", nil},
		{"quick recall", "PWSTANDBY", `"power":"On","soundMode":"QUICK2"`, "Rejected", "InvalidSoundMode", nil},
		{"unknown power", "PWSTANDBY", `"power":"Off"`, "Rejected", "InvalidCommand", nil},
		{"no request", "PWSTANDBY", `"power":null`, "Rejected", "InvalidCommand", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				fake.power = c.power
				receiver := directReceiver(fake)
				api, operator, _ := reachedController(t, receiver)
				passWith(t, api, operator, directRoute(t, receiver, "route", c.fields, time.Now()))
				synctest.Wait()
				mustDeepEqual(t, api.lastRouteResult(t), ReceiverCommandResult{ID: "route", Result: c.result, Reason: c.reason})
				mustDeepEqual(t, setCommands(fake), c.want)
				mustMatch(t, len(api.powers), 0)
				mustMatch(t, operator.units[receiver.Metadata.Name].powerApplied(), equipment.Power(""))
			})
		})
	}
}

func TestDirectRouteWiiM(t *testing.T) {
	for _, c := range []struct {
		fields, result, reason string
		want                   []string
	}{
		{`"power":"Standby"`, "Rejected", "UnsupportedStandby", nil},
		{`"input":"GAME"`, "Rejected", "InvalidInput", nil},
		{`"input":"hdmi","soundMode":"STEREO"`, "Rejected", "UnsupportedSoundMode", nil},
		{`"power":"On","input":"hdmi"`, "Sent", "CommandSent", []string{"setPlayerCmd:switchmode:hdmi"}},
	} {
		t.Run(c.fields, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				amp := startFakeWiim(t)
				receiver := directAmp(amp)
				api, operator, _ := reachedController(t, receiver)
				passWith(t, api, operator, directRoute(t, receiver, "amp", c.fields, time.Now()))
				synctest.Wait()
				mustDeepEqual(t, api.lastRouteResult(t), ReceiverCommandResult{ID: "amp", Result: c.result, Reason: c.reason})
				mustDeepEqual(t, amp.sent(), c.want)
			})
		})
	}
}

func TestDirectRouteExpires(t *testing.T) {
	for _, age := range []time.Duration{-time.Second, 5 * time.Second} {
		t.Run(age.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				receiver := directReceiver(fake)
				api, operator, _ := reachedController(t, receiver)
				passWith(t, api, operator, directRoute(t, receiver, "old", `"power":"On"`, time.Now().Add(-age)))
				synctest.Wait()
				mustMatch(t, api.lastRouteResult(t).Reason, "Expired")
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

func TestDirectRouteRespectsOtherWriters(t *testing.T) {
	for _, c := range []struct {
		reason string
		change func(*Receiver)
	}{
		{"SessionPresent", func(r *Receiver) { r.Status.Session = &ReceiverSession{Player: "room/main", Input: "GAME"} }},
		{"PowerPending", func(r *Receiver) { r.Spec.Power = equipment.PowerStandby; r.Metadata.Generation++ }},
	} {
		t.Run(c.reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				receiver := directReceiver(fake)
				api, operator, _ := reachedController(t, receiver)
				change := directRoute(t, receiver, "route", `"power":"On","input":"GAME"`, time.Now())
				c.change(&change)
				passWith(t, api, operator, change)
				synctest.Wait()
				mustMatch(t, api.lastRouteResult(t).Reason, c.reason)
				mustDeepEqual(t, setCommands(fake), []string(nil))
			})
		})
	}
}

func TestDirectRouteLeavesManualInputAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := startFakeDenon(t)
		receiver := directReceiver(fake)
		receiver.Spec.Power = equipment.PowerStandby
		api, operator, _ := reachedController(t, receiver)
		route := directRoute(t, receiver, "start", `"power":"On","input":"GAME"`, time.Now())
		passWith(t, api, operator, route)
		synctest.Wait()
		mustDeepEqual(t, setCommands(fake), []string{"PWON", "SIGAME"})
		mustMatch(t, operator.units[receiver.Metadata.Name].powerApplied(), equipment.PowerStandby)
		fake.answer("SITV")
		passWith(t, api, operator, route)
		operator.stopAll()
		synctest.Wait()
		next, restarted, _ := reachedController(t, route)
		passWith(t, next, restarted, route)
		fake.refuseEveryCommand(t, quietPeriod)
	})
}
