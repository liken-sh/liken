package main

import (
	"testing"
	"testing/synctest"
	"time"
)

type volumeCommandSeen struct {
	at    time.Time
	level float64
}

// amplifier reports each volume command 45 ms after it arrives, as a
// Denon does. Every report gives the Receiver a new resourceVersion.
func (w *world) amplifier(key string) *[]volumeCommandSeen {
	seen := &[]volumeCommandSeen{}
	following := w.stored
	w.stored = func(target string, patch doc) {
		if following != nil {
			following(target, patch)
		}
		command, ok := lookup(patch, "status.commands.volume").(doc)
		if target != key || !ok {
			return
		}
		*seen = append(*seen, volumeCommandSeen{time.Now(), command["level"].(float64)})
		time.AfterFunc(45*time.Millisecond, func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.store(key, merge(w.data[key], doc{"status": doc{
				"zones":   doc{"main": doc{"volume": string(encoded(command["level"]))}},
				"results": doc{"volume": doc{"id": command["id"], "result": "Sent"}},
			}}))
		})
	}
	return seen
}

func longestGap(seen []volumeCommandSeen) time.Duration {
	longest := time.Duration(0)
	for i := 1; i < len(seen); i++ {
		longest = max(longest, seen[i].at.Sub(seen[i-1].at))
	}
	return longest
}

func (w *world) hold(suffix string, first, count int) {
	for i := first; i < first+count; i++ {
		w.status(controlKey+suffix, doc{"player": doc{"volumeAsk": doc{"id": i, "at": now(), "level": 30 + i, "mute": false}}})
		time.Sleep(100 * time.Millisecond)
	}
	synctest.Wait()
}

func (w *world) latency(delay time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.readDelay, w.writeDelay = delay, delay
}

func TestAHeldKeyReachesASlowAPIServerEveryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		seen := w.amplifier(receiverKey)
		w.latency(50 * time.Millisecond)
		w.hold("", 1, 30)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if n := len(*seen); n != 30 {
			t.Errorf("the receiver got %d commands for 30 requests", n)
		}
		if gap := longestGap(*seen); gap > 150*time.Millisecond {
			t.Errorf("longest gap %s, want about 100ms", gap)
		}
		w.check(receiverKey, "status.commands.volume.level", 60)
		w.check(controlKey, "status.provider.volume.level", 60)
		id := w.get(receiverKey, "status.commands.volume.id")
		w.check(roomKey, "status.commands.volume.id", id)
		w.check(roomKey, "status.commands.volume.result", "Sent")
	})
}

func TestTheRoomRecordsAHeldKeyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.amplifier(receiverKey)
		before := len(w.writes[roomKey])
		w.hold("", 1, 20)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if n := len(w.writes[roomKey]) - before; n != 1 {
			t.Fatalf("got %d status writes for one hold, want one", n)
		}
	})
}

func TestAStalledPassDoesNotHoldBackTheVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		seen := w.amplifier(receiverKey)
		w.slowWrite, w.writeDelay = controlKey, time.Second
		w.hold("", 1, 20)
		if gap := longestGap(*seen); len(*seen) != 20 || gap > 110*time.Millisecond {
			t.Fatalf("got %d commands with a gap of %s during a slow provider report", len(*seen), gap)
		}
		time.Sleep(5 * time.Second)
	})
}

func TestReleaseCancelsAVolumeCommandInFlight(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change doc
	}{
		{"observe", doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}}},
		{"deletion", doc{"metadata": doc{"deletionTimestamp": "2026-12-22T00:00:00Z"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.slowWrite, w.writeDelay = receiverKey, 300*time.Millisecond
				w.volume(1, 31)
				w.change(roomKey, tc.change)
				w.volume(2, 33)
				time.Sleep(5 * time.Second)
				synctest.Wait()
				if got := lookup(w.writes[receiverKey][0], "status.commands.volume.level"); got != 31.0 {
					t.Fatalf("first write set level %v, want the command in flight", got)
				}
				w.check(receiverKey, "status.commands.volume", nil)
				w.check(controlKey, "status.provider", nil)
				w.check(roomKey, "metadata.finalizers", []string{})
				if n := len(w.writes[receiverKey]); n != 2 {
					t.Fatalf("got %d receiver writes, want the command and its cancellation", n)
				}
			})
		})
	}
}

func TestStoppingWaitsForTheVolumeCommandInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.slowWrite, w.writeDelay = receiverKey, 300*time.Millisecond
		holder := w.lease.Holder()
		during := ""
		w.stored = func(string, doc) { during = w.lease.Holder() }
		w.volume(1, 31)
		w.volume(2, 33)
		w.stop()
		w.stop = nil
		if during != holder {
			t.Fatalf("Lease holder %q when the last command landed, want %q", during, holder)
		}
		w.check(receiverKey, "status.commands.volume.level", 31)
	})
}

func TestTwoRoomsHoldTheirVolumeKeysTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.addStudio("-two")
		w.start()
		one, two := w.amplifier(receiverKey), w.amplifier(receiverKey+"-two")
		w.latency(50 * time.Millisecond)
		for i := range 15 {
			w.volume(i+1, 31+i)
			w.status(controlKey+"-two", doc{"player": doc{"volumeAsk": doc{"id": i + 1, "at": now(), "level": 60 - i, "mute": false}}})
			time.Sleep(100 * time.Millisecond)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		for _, seen := range [][]volumeCommandSeen{*one, *two} {
			if gap := longestGap(seen); len(seen) != 15 || gap > 150*time.Millisecond {
				t.Errorf("got %d commands with a gap of %s", len(seen), gap)
			}
		}
		w.check(receiverKey, "status.commands.volume.level", 45)
		w.check(receiverKey+"-two", "status.commands.volume.level", 46)
	})
}

func TestAWatchGapMidHoldAdoptsWhatItMissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.hold("", 1, 3)
		w.check(receiverKey, "status.commands.volume.level", 33)
		w.server.SetDown(true)
		synctest.Wait()
		w.volume(4, 34)
		w.server.SetDown(false)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.volume.level", 33)
		w.volume(5, 35)
		w.check(receiverKey, "status.commands.volume.level", 35)
	})
}

func TestAnEditStopsTheVolumeDuringAStalledPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.slowWrite, w.writeDelay = controlKey, 2*time.Second
		w.zone(doc{"volume": "18"})
		w.change(roomKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}})
		w.volume(1, 31)
		w.check(receiverKey, "status.commands", nil)
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.condition("Observing", "True")
	})
}

// The player's watch still works, but a release could go unseen.
func TestVolumeStopsWhileTheRoomCannotBeWatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.mu.Lock()
		w.refused = "theaters"
		close(w.watches["theaters"])
		delete(w.watches, "theaters")
		w.mu.Unlock()
		time.Sleep(5 * time.Second)
		w.volume(1, 31)
		w.check(receiverKey, "status.commands", nil)
		w.mu.Lock()
		w.refused = ""
		w.mu.Unlock()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.volume(2, 33)
		w.check(receiverKey, "status.commands.volume.level", 33)
	})
}

func TestAnExpiredVolumeRequestIsNeverSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		at := now()
		time.Sleep(5 * time.Second)
		w.player(doc{"volumeAsk": doc{"id": 1, "at": at, "level": 31}})
		w.check(receiverKey, "status.commands", nil)

		// This one expires while the API server refuses it.
		w.intercept = func(string, doc) int { return 409 }
		w.volume(2, 32)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		w.intercept = nil
		attempts := len(w.writes[receiverKey])
		if attempts < 5 || attempts > 20 {
			t.Errorf("got %d attempts in five seconds, want a bounded backoff", attempts)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestAPersonsLaterPressReplacesAnotherVolumeCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.beforeWatch(receiverKey, doc{"status": doc{"commands": doc{"volume": doc{"id": "someone-else", "level": 20}}}})
		w.volume(1, 31)
		w.check(receiverKey, "status.commands.volume.level", 31)
	})
}

func TestVolumeStopsWhenItsDevicesOrSessionGo(t *testing.T) {
	for _, tc := range []struct {
		name string
		lose func(*world)
	}{
		{"receiver deleted", func(w *world) {
			w.mu.Lock()
			w.store(receiverKey, nil)
			w.mu.Unlock()
		}},
		{"session replaced", func(w *world) { w.player(doc{"session": "next"}) }},
		{"receiver taken back", func(w *world) { w.status(receiverKey, doc{"conditions": nil}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.intercept = func(key string, _ doc) int {
					if key == receiverKey {
						return 409
					}
					return 0
				}
				w.volume(1, 31)
				tc.lose(w)
				w.mu.Lock()
				w.intercept = nil
				w.mu.Unlock()
				time.Sleep(10 * time.Second)
				synctest.Wait()
				w.check(receiverKey, "status.commands.volume", nil)
			})
		})
	}
}

// A power edit moves the Player to a new generation. Media and theater
// carry the same session through it.
func TestVolumeResumesOnceThePlayerAcknowledgesAnEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.change(playerKey, doc{"metadata": doc{"generation": 2}})
		w.volume(1, 31)
		w.check(receiverKey, "status.commands", nil)
		w.change(playerKey, doc{"status": doc{"control": doc{"observedGeneration": 2}}})
		w.player(doc{"generation": 2})
		w.check(receiverKey, "status.commands.volume.level", 31)
	})
}
