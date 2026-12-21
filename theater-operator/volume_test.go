package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func (w *world) volume(id, level int) {
	w.player(doc{"volumeAsk": doc{"id": id, "at": now(), "level": level, "mute": false}})
}

func TestHeldVolumeKeepsUpWithMediaDuringReceiverFeedback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.readDelay = 20 * time.Millisecond
		w.volume(1, 31)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 31)

		// A report for the last press reaches the API ahead of its watch.
		w.beforeWatch(receiverKey, doc{"status": doc{"zones": doc{"main": doc{"volume": "31"}}}})
		w.volume(2, 33)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
		w.check(controlKey, "status.provider.volume.level", 31)
		w.volume(3, 35)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 35)
	})
}

func TestVolumeConflictRetriesWithinTheRepeatInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(receiverKey, 409)
		w.volume(1, 32)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 32)
		w.check(receiverKey, "status.commands.volume.id", lookup(w.writes[receiverKey][0], "status.commands.volume.id"))
	})
}

func TestVolumeConflictYieldsToTheNextPressAfterOneRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.intercept = func(string, doc) int { return 409 }
		w.volume(1, 31)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume", nil)
		if n := len(w.writes[receiverKey]); n != 2 {
			t.Fatalf("got %d attempts during a conflict, want one retry", n)
		}
		w.intercept = nil
		w.volume(2, 33)
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
	})
}

func TestVolumeDuringOwnershipCheckSendsOnlyTheLatestLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.readDelay = 15 * time.Millisecond
		w.slowRead = roomsPath
		w.volume(1, 31)
		time.Sleep(5 * time.Millisecond)
		w.volume(2, 33)
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
		if n := len(w.writes[receiverKey]); n != 1 {
			t.Fatalf("got %d receiver writes, want only the latest target", n)
		}
	})
}

func TestVolumeRetryRespectsAReleaseAheadOfTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.readDelay = 10 * time.Millisecond
		w.volume(1, 31)
		w.beforeWatch(roomKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}})
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.check(controlKey, "status.provider", nil)
		w.condition("Observing", "True")
	})
}
