package main

import (
	"testing"
	"testing/synctest"
)

func TestControlChangeWaitsForThePreviousBindingToClear(t *testing.T) {
	for _, tc := range []struct {
		name, path string
	}{
		{"read", controlPath("house", "room")},
		{"clear", controlPath("house", "room") + "/status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				r.player().Spec.Control = nil
				r.player().Metadata.Generation++
				r.cluster.fails[tc.path] = true
				r.pass()
				mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: controlExternal, Name: "room", ObservedGeneration: 3})
				delete(r.cluster.fails, tc.path)
				r.pass()
				mustMatch(t, r.control.Status.Player, nil)
				mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: controlLocal, ObservedGeneration: 4})
			})
		})
	}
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
