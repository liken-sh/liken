package main

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/equipment-operator/cec"
)

// During rollout, the API server can still return a session after
// clients have stopped writing one.
func TestReceiverIgnoresStoredSessions(t *testing.T) {
	for _, mode := range []string{"{}", `{"controlMode":"Direct"}`} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := startFakeDenon(t)
				r := directReceiver(fake)
				mustSucceed(t, json.Unmarshal([]byte(mode), &r.Spec))
				api, operator, _ := reachedController(t, r)
				mustSucceed(t, json.Unmarshal([]byte(`{"controlMode":"Legacy","session":{"player":"example/main","input":"GAME","active":true}}`), &r.Status))
				passWith(t, api, operator, r)
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string(nil))
				passWith(t, api, operator, directRoute(t, r, "new", `"power":"On"`, time.Now()))
				synctest.Wait()
				mustDeepEqual(t, setCommands(fake), []string{"PWON"})
			})
		})
	}
}

func TestTelevisionIgnoresStoredSessions(t *testing.T) {
	for _, mode := range []string{"{}", `{"controlMode":"Direct"}`} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wire := busWithTV(televisionTV(cec.PowerStandby))
				tv := lounge("")
				mustSucceed(t, json.Unmarshal([]byte(mode), &tv.Spec))
				api := controlling(t, wire, tv)
				api.scanned(t, "node-1")
				before := len(wire.Sent())
				mustSucceed(t, json.Unmarshal([]byte(`{"controlMode":"Legacy","session":{"player":"example/main","display":"acm-0001-receiver"}}`), &tv.Status))
				tv.Status.Commands = requestingPower("new", "Read").Status.Commands
				api.putTelevision(tv)
				mustMatch(t, powerReply(t, api, "new").Power, "Standby")
				mustDeepEqual(t, wire.Sent()[before:], []cec.Message{cec.GiveDevicePowerStatus(4, 0)})
			})
		})
	}
}

func TestDevicesReportDirectControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := directReceiver(startFakeDenon(t))
		api := startFakeAPI(t)
		api.setReceivers(r)
		operator := startController(t, api)
		mustSucceed(t, operator.pass(t.Context()))
		s := api.waitForStatus(t, connected)
		checkDirectControl(t, s.Conditions, r.Metadata.Generation)

		bus := controlling(t, fakeCECBus(), lounge(""))
		bus.scanned(t, "node-1")
		runEventedLoop(t, bus)
		tv := bus.waitForTelevision(t, "lounge", func(tv Television) bool {
			return conditionOf(tv.Status.Conditions, "InCharge").Status == ConditionTrue
		})
		checkDirectControl(t, tv.Status.Conditions, tv.Metadata.Generation)
	})
}

func checkDirectControl(t *testing.T, conditions []Condition, generation int64) {
	t.Helper()
	c := conditionOf(conditions, "ControlReady")
	mustMatch(t, c.Status, ConditionTrue)
	mustMatch(t, c.Reason, "DirectControl")
	mustMatch(t, c.ObservedGeneration, generation)
}
