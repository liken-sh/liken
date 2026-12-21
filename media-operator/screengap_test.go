package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestAScreenThatResolvesAgainRestartsTheBoundForTheNextGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		session := r.control.Status.Player.Session
		claim := r.cluster.claims[idleClaimName("theater")]
		allocated := claim.Status
		claim.Status = nil
		r.pass()
		time.Sleep(screenGapBound - time.Second)
		claim.Status = allocated
		r.pass()
		claim.Status = nil
		r.pass()
		time.Sleep(time.Second)
		r.pass()
		mustMatch(t, r.control.Status.Player.Session, session)
		mustMatch(t, r.control.Status.Player.Screen.Monitor, testMonitor)
	})
}

func TestADeletedPlayerLeavesNoScreenForTheNextPlayerOfThatName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		runPlayers(r.media, nil, nil)
		delete(r.cluster.claims, idleClaimName("theater"))
		r.pass()
		mustMatch(t, r.control.Status.Player.Screen, nil)
	})
}

func TestAScreenGapWakesThePassAtTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		wake := r.media.wake
		delete(r.cluster.claims, idleClaimName("theater"))
		r.pass()
		received(wake)
		time.Sleep(screenGapBound - time.Second)
		synctest.Wait()
		mustMatch(t, received(wake), false)
		time.Sleep(time.Second)
		synctest.Wait()
		mustMatch(t, received(wake), true)
	})
}
