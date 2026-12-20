package main

import (
	"testing"
	"testing/synctest"
)

func TestControlHandoffWaitsForTheLegacyWriters(t *testing.T) {
	cases := []struct {
		name string
		fail func(*controlledRoom, *Receiver)
	}{
		{"receiver list", func(r *controlledRoom, _ *Receiver) { r.cluster.fails[receiversPath] = true }},
		{"control read", func(r *controlledRoom, _ *Receiver) { r.cluster.fails[controlPath("house", "room")] = true }},
		{"cached receiver", func(r *controlledRoom, v *Receiver) { v.Status.Session = nil; r.cluster.sessionsFail = true }},
		{"old spec", func(r *controlledRoom, v *Receiver) { v.Spec.Session = v.Status.Session; r.cluster.sessionsFail = true }},
		{"old spec after rewire", func(r *controlledRoom, v *Receiver) {
			v.Spec.Session = v.Status.Session
			v.Status.Session = &ReceiverSession{Player: "house/other"}
			r.cluster.sessionsFail = true
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.player().Spec.Control = nil
				r.pass()
				r.player().Spec.Control = &ControlChoice{Mode: controlLocal}
				r.player().Metadata.Generation++
				c.fail(r, r.cluster.receivers["den-receiver"])
				r.pass()
				mustMatch(t, r.player().Status.Control.ObservedGeneration, int64(3))
				clear(r.cluster.fails)
				r.cluster.sessionsFail = false
				r.pass()
				mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: controlLocal, ObservedGeneration: 4})
			})
		})
	}
}

func TestControlSkipsTheReplacedReceiversOldSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.player().Spec.Control = nil
		r.pass()
		replacement := denonReceiver()
		replacement.Metadata.UID = "replacement"
		replacement.Status.Session = &ReceiverSession{Player: "house/other"}
		r.cluster.receivers["den-receiver"] = replacement
		r.player().Spec.Control = &ControlChoice{Mode: controlLocal}
		r.player().Metadata.Generation++
		r.pass()
		mustMatch(t, r.player().Status.Control.Mode, controlLocal)
		mustMatch(t, replacement.Status.Session.Player, "house/other")
	})
}

func TestControlStatusCannotAcknowledgeAConcurrentPowerEdit(t *testing.T) {
	cluster := volumeCluster()
	player := cluster.players["theater"]
	player.Metadata.ResourceVersion = "1"
	player.Metadata.Generation = 1
	stale := *player
	player.Metadata.ResourceVersion = "2"
	player.Metadata.Generation = 2
	player.Spec.Power = playerPowerOff
	media := testOperator(t, cluster, make(chan struct{}, 1))
	desired := PlayerStatus{Control: &ControlStatus{Mode: controlLocal, ObservedGeneration: 1}}
	mustSucceed(t, writePlayerStatus(media.client, media.view.players.Versions, &stale, desired))
	mustMatch(t, cluster.players["theater"].Status.Control, nil)
}

func TestControlDropsAWritingTargetAfterAScaleChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		pending := r.media.controls.bound[enginePlayer].device()
		r.control.Status.Provider.Volume.Step = 2
		r.pass()
		mustSucceed(t, r.media.writeVolumeAsk(enginePlayer, pending, VolumeAsk{Level: -29.5}))
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
	})
}
