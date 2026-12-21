package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestControlLeaseRenewalAndExpiryWakeThePass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		wake := make(chan struct{}, 1)
		r.media.view.leases.wake = wake
		r.connect()
		mustMatch(t, received(wake), true)
		mustMatch(t, strings.Contains(r.server.requests[0], "fieldSelector=metadata.name%3Dprovider"), true)
		session := r.control.Status.Player.Session
		time.Sleep(8 * time.Second)
		r.lease.send(t, "MODIFIED", roomLease(roomLeader.HolderIdentity))
		synctest.Wait()
		mustMatch(t, received(wake), true)
		r.pass()
		time.Sleep(2 * time.Second)
		mustMatch(t, received(wake), false)
		mustMatch(t, r.control.Status.Player.Session, session)
		time.Sleep(8 * time.Second)
		synctest.Wait()
		mustMatch(t, received(wake), true)
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.pass()
		mustMatch(t, r.control.Status.Player.Session != session, true)
		mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
		mustMatch(t, r.control.Status.Player.InputAsk, nil)
		levels := r.messages[theaterVolumeTopic()]
		last := levels[len(levels)-1]
		mustMatch(t, last.retained, true)
		mustMatch(t, strings.Contains(string(last.payload), `"available":false`), true)
		mustMatch(t, strings.Contains(string(last.payload), `"level":0.5`), true)
	})
}

func TestControlLeaseChangesDiscardQueuedAsks(t *testing.T) {
	for _, event := range []string{"DELETED", "MODIFIED"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				session := r.control.Status.Player.Session
				press(r.media, "KEY_VOLUMEUP", 1)
				synctest.Wait()
				r.lease.send(t, event, roomLease("leader-b"))
				synctest.Wait()
				r.pass()
				mustMatch(t, r.control.Status.Player.Session != session, true)
				mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
				mustMatch(t, r.control.Status.Player.InputAsk, nil)
				r.pass()
				mustMatch(t, len(r.cluster.sinkCommands), 0)
			})
		})
	}
}

func TestControlRejectsTheFirstReportFromTheWrongLeaseHolder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		session := r.control.Status.Player.Session
		ref := roomLeader
		ref.HolderIdentity = "former"
		r.control.Status.Provider = &ProviderReport{Session: session, LeaseRef: ref}
		r.pass()
		r.pass()
		mustMatch(t, r.control.Status.Player.Session != session, true)
		r.connect()
		press(r.media, "KEY_UP", 1)
		r.pass()
		mustMatch(t, r.control.Status.Player.InputAsk.Action, "ensure")
	})
}

func TestControlRechecksTheProviderWhenAWritingPassResumes(t *testing.T) {
	cases := []struct {
		name      string
		interrupt func(*testing.T, *controlledRoom)
	}{
		{"holder changed", func(t *testing.T, r *controlledRoom) { r.lease.send(t, "MODIFIED", roomLease("leader-b")) }},
		{"player replaced", func(t *testing.T, r *controlledRoom) {
			r.player().Metadata.UID = "replacement"
			r.player().Metadata.ResourceVersion = "20"
		}},
		{"provider withdrew its request", func(t *testing.T, r *controlledRoom) { r.control.Status.Provider.ScreenAsk = nil }},
		{"request expired", func(t *testing.T, r *controlledRoom) { time.Sleep(5 * time.Second) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				ask := &ControlAction{ID: 1, Action: "Wake", At: time.Now().UTC().Format(time.RFC3339Nano)}
				r.control.Status.Provider.ScreenAsk = ask
				press(r.media, "KEY_HOMEPAGE", 1)
				release := r.cluster.hold("PATCH " + controlPath("house", "room") + "/status")
				defer release()
				go runPlayers(r.media, []Player{*r.player()}, nil)
				synctest.Wait()
				c.interrupt(t, r)
				synctest.Wait()
				release()
				synctest.Wait()
				mustMatch(t, len(r.messages[playerPowerTopic(defaultTopicBase, "house", "theater")]), 0)
			})
		})
	}
}

func TestControlRequiresPermissionToWatchTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.lease.forbidWatch = true
		r.connect()
		press(r.media, "KEY_HOMEPAGE", 1)
		r.pass()
		mustMatch(t, r.control.Status.Player.InputAsk, nil)
		r.player().Spec.Control = &ControlChoice{Mode: controlLocal}
		r.pass()
		mustMatch(t, r.player().Status.Control.Mode, controlLocal)
	})
}

func TestControlVolumeCanStepAfterALatePassSeesATimelyRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		time.Sleep(9950 * time.Millisecond)
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		press(r.media, "KEY_VOLUMEUP", 2)
		r.lease.send(t, "MODIFIED", roomLease(roomLeader.HolderIdentity))
		synctest.Wait()
		time.Sleep(250 * time.Millisecond)
		r.pass()
		previous := r.control.Status.Player.VolumeAsk
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk.ID > previous.ID, true)
	})
}

func TestControlFallbackDropsACoalescedWriteWhenTheHolderChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		r.control.Status.Provider.Volume = nil
		r.pass()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		press(r.media, "KEY_VOLUMEUP", 2)
		r.lease.send(t, "MODIFIED", roomLease("leader-b"))
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatch(t, len(r.cluster.sinkCommands), 1)
	})
}
