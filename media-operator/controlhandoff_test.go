package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestControlWaitsForLegacySessionReleaseAndRestoration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		r.player().Spec.Control = nil
		r.player().Metadata.Generation++
		r.cluster.sessionsFail = true
		r.pass()
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, r.player().Status.Control == nil || r.player().Status.Control.ObservedGeneration < 4, true)
		r.cluster.sessionsFail = false
		r.pass()
		mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: "Legacy", ObservedGeneration: 4})
		receiver := r.cluster.receivers["den-receiver"]
		mustMatch(t, receiver.Status.Session.Player, "house/theater")
		press(r.media, "KEY_HOMEPAGE", 1)
		mustMatch(t, receiver.Status.Session.InputAsk.Action, inputShow)
		r.player().Spec.Control = &ControlChoice{Mode: "External", Name: "room"}
		r.player().Metadata.Generation++
		r.cluster.sessionsFail = true
		r.pass()
		mustMatch(t, r.player().Status.Control == nil || r.player().Status.Control.ObservedGeneration < 5, true)
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, wiredReceiver(r.media), "none")
		r.cluster.sessionsFail = false
		r.pass()
		mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: "External", Name: "room", ObservedGeneration: 5})
		mustMatch(t, r.player().Status.Receiver, nil)
		mustMatch(t, receiver.Status.Session, nil)
		mustMatch(t, r.control.Status.Player.InputAsk, nil)
	})
}

func TestControlRollbackWaitsForAScreenAcrossPasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		delete(r.cluster.claims, idleClaimName("theater"))
		r.pass()
		time.Sleep(screenGapBound)
		r.pass()
		r.player().Spec.Control = nil
		r.player().Metadata.Generation++
		r.pass()
		r.pass()
		mustMatch(t, r.player().Status.Control == nil || r.player().Status.Control.ObservedGeneration < 4, true)
		r.cluster.claims[idleClaimName("theater")] = allocatedIdleClaim()
		r.pass()
		mustMatch(t, r.player().Status.Control.Mode, "Legacy")
		mustMatch(t, r.cluster.receivers["den-receiver"].Status.Session.Player, "house/theater")
	})
}

func TestControlHandoffDropsPendingVolumeAndTheRestOfAHeldPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		press(r.media, "KEY_VOLUMEUP", 2)
		r.player().Spec.Control = &ControlChoice{Mode: "Local"}
		r.player().Metadata.Generation++
		r.pass()
		press(r.media, "KEY_VOLUMEUP", 2)
		time.Sleep(time.Second)
		r.pass()
		mustMatch(t, len(r.cluster.sinkSessions), 0)
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: "Local", ObservedGeneration: 4})
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		mustMatch(t, len(r.cluster.sinkSessions), 1)
	})
}

func TestControlNeedsMutualReferencesAndCurrentUIDs(t *testing.T) {
	cases := []struct {
		name   string
		change func(*controlledRoom)
	}{
		{"the provider control was replaced", func(r *controlledRoom) { r.control.Metadata.UID = "replacement" }},
		{"the player was replaced", func(r *controlledRoom) { r.player().Metadata.UID = "replacement" }},
		{"the screen moved", func(r *controlledRoom) { r.cluster.slices[0].Spec.NodeName = "other" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				press(r.media, "KEY_HOMEPAGE", 1)
				session := r.control.Status.Player.Session
				c.change(r)
				r.pass()
				mustMatch(t, r.control.Status.Player.Session != session, true)
				mustMatch(t, r.control.Status.Player.InputAsk, nil)
				mustMatch(t, r.control.Status.Player.UID, r.player().Metadata.UID)
			})
		})
	}
}

func TestControlIgnoresAOneWayReference(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.control.Spec.PlayerRef.Name = "different"
		r.pass()
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, r.player().Status.Control, nil)
		mustMatch(t, r.player().Status.Receiver, nil)
	})
}

func TestControlClearsADeletedPlayersBlockAfterAnApplyFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		path := controlPath("house", "room") + "/status"
		r.cluster.fails[path] = true
		runPlayers(r.media, nil, nil)
		mustMatch(t, r.control.Status.Player != nil, true)
		delete(r.cluster.fails, path)
		runPlayers(r.media, nil, nil)
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, r.control.Status.Provider != nil, true)
	})
}

func TestControlKeepsTheCurrentRequestAcrossAnApplyRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		path := controlPath("house", "room") + "/status"
		r.cluster.fails[path] = true
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
		delete(r.cluster.fails, path)
		r.pass()
		mustMatch(t, requestedLevel(t, r.control.Status.Player), -29.5)
		mustMatch(t, r.control.Status.Player.InputAsk.Action, inputEnsure)
	})
}

func TestControlHandoffClearsOnlyThePreviousPlayersSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.player().Spec.Control = nil
		r.pass()
		receiver := r.cluster.receivers["den-receiver"]
		receiver.Spec.Session = receiver.Status.Session
		receiver.Status.Session = &ReceiverSession{Player: "house/other"}
		r.player().Spec.Control = &ControlChoice{Mode: controlLocal}
		r.player().Metadata.Generation++
		r.pass()
		mustMatch(t, r.player().Status.Control.Mode, controlLocal)
		mustMatch(t, receiver.Spec.Session, nil)
		mustMatch(t, receiver.Status.Session != nil, true)
	})
}

func TestControlRollbackReplacesALegacyReceiverAndForgetsItsAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.player().Spec.Control = nil
		r.player().Metadata.Generation++
		r.cluster.receivers["den-receiver"].Metadata.UID = "previous"
		r.pass()
		press(r.media, "KEY_HOMEPAGE", 1)
		replacement := denonReceiver()
		replacement.Metadata.UID = "replacement"
		r.cluster.receivers["den-receiver"] = replacement
		r.pass()
		mustMatch(t, r.player().Status.Control.Mode, controlLegacy)
		mustMatch(t, replacement.Status.Session != nil, true)
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		mustMatch(t, replacement.Status.Session.InputAsk, nil)
	})
}
