package main

import (
	"strconv"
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

func TestVolumeDuringASendSendsOnlyTheLatestLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.slowWrite, w.writeDelay = receiverKey, 300*time.Millisecond
		w.volume(1, 31)
		for i := range 3 {
			w.volume(i+2, 33+i)
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 35)
		if n := len(w.writes[receiverKey]); n != 2 {
			t.Fatalf("got %d receiver writes, want the first and the latest target", n)
		}
	})
}

// The volume does not wait for a read of the room, so a command can go
// out just before the watch delivers a release. The release cancels it.
func TestAReleaseCancelsAVolumeCommandSentAheadOfTheWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.beforeWatch(roomKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}})
		w.volume(1, 31)
		w.check(receiverKey, "status.commands.volume.level", 31)
		w.change(roomKey, doc{})
		w.volume(2, 33)
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume", nil)
		w.check(controlKey, "status.provider", nil)
		w.condition("Observing", "True")
	})
}

func TestAThrottledRequestGivesWayToTheLatestLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(receiverKey, 429)
		w.volume(1, 31)
		time.Sleep(100 * time.Millisecond)
		w.volume(2, 33)
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
		if n := len(w.writes[receiverKey]); n != 2 {
			t.Fatalf("got %d attempts, want the throttled one and the latest target", n)
		}
	})
}

func TestAThrottledRequestWaitsAsLongAsTheAPIServerAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.retryAfter = "3"
		w.failNext(receiverKey, 429)
		w.volume(1, 31)
		time.Sleep(2900 * time.Millisecond)
		w.volume(2, 33)
		w.check(receiverKey, "status.commands.volume.level", 31)
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
	})
}

func TestARefusedVolumeRequestIsNotSentAgain(t *testing.T) {
	for _, code := range []int{403, 404, 422} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.intercept = func(key string, _ doc) int {
					if key == receiverKey {
						return code
					}
					return 0
				}
				w.volume(1, 31)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if n := len(w.writes[receiverKey]); n != 1 {
					t.Fatalf("got %d attempts, want one", n)
				}
				w.intercept = nil
				w.volume(2, 33)
				w.check(receiverKey, "status.commands.volume.level", 33)
			})
		})
	}
}

func TestALostResponseKeepsOneVolumeCommandID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(receiverKey, 500)
		w.volume(1, 32)
		time.Sleep(time.Second)
		synctest.Wait()
		writes := w.writes[receiverKey]
		if len(writes) != 2 {
			t.Fatalf("got %d attempts, want one retry", len(writes))
		}
		first := lookup(writes[0], "status.commands.volume.id")
		w.check(receiverKey, "status.commands.volume.id", first)
		w.check(roomKey, "status.commands.volume.id", first)
	})
}
