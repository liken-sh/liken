package main

import (
	"testing"
	"testing/synctest"
	"time"
)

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
		mustMatch(t, len(r.cluster.sinkCommands), 0)
		mustMatch(t, r.control.Status.Player, nil)
		mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: "Local", ObservedGeneration: 4})
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		mustMatch(t, len(r.cluster.sinkCommands), 1)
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
