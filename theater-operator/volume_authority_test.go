package main

import (
	"path"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// volumeLevels returns the level of each volume command that the first
// Theater of a room sent to its receiver.
func (w *world) volumeLevels(suffix string) []any {
	w.mu.Lock()
	defer w.mu.Unlock()
	levels := []any{}
	for _, patch := range w.writes[receiverKey+suffix] {
		id, _ := lookup(patch, "status.commands.volume.id").(string)
		if strings.HasPrefix(id, "studio"+suffix+"-uid/") {
			levels = append(levels, lookup(patch, "status.commands.volume.level"))
		}
	}
	return levels
}

// replace deletes an object and creates another with the same name.
func (w *world) replace(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := merge(w.data[key], doc{"metadata": doc{"uid": path.Base(key) + "-next"}})
	w.store(key, nil)
	w.store(key, next)
}

// A pass reads every room and then works through them. The first room
// stalls it, so the second gets its grant from an old copy of the room.
// The map of rooms has no order, so both rooms see the same change.
func TestAnOldCopyOfTheRoomGrantsNoVolume(t *testing.T) {
	both := func(change func(*world, string)) func(*world) {
		return func(w *world) { change(w, ""); change(w, "-two") }
	}
	for _, tc := range []struct {
		name   string
		change func(*world)
	}{
		{"receiver replaced", both(func(w *world, suffix string) { w.replace(receiverKey + suffix) })},
		{"room replaced", both(func(w *world, suffix string) { w.replace(roomKey + suffix) })},
		{"room deleted", both(func(w *world, suffix string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.store(roomKey+suffix, nil)
		})},
		{"room edited", both(func(w *world, suffix string) {
			w.change(roomKey+suffix, doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}})
		})},
		{"watch reopened", func(w *world) {
			w.mu.Lock()
			defer w.mu.Unlock()
			close(w.watches["displays"])
			delete(w.watches, "displays")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.addStudio("-two")
				w.start()
				w.writeDelay = 4 * time.Second
				w.zone(doc{"volume": "18"})
				// The pass above is writing. The next one reads both rooms,
				// and the first of them holds it up in turn.
				for _, suffix := range []string{"", "-two"} {
					w.status(receiverKey+suffix, doc{"zones": doc{"main": doc{"volume": "20"}}})
				}
				time.Sleep(5 * time.Second)
				tc.change(w)
				// The second room has its grant when it checks its owner.
				pressed := false
				w.onNextRead(roomsPath, func() int {
					pressed = true
					for _, key := range []string{controlKey, controlKey + "-two"} {
						w.store(key, merge(w.data[key], doc{"status": doc{"player": doc{"volumeAsk": doc{"id": 1, "at": now(), "level": 31}}}}))
					}
					return 0
				})
				time.Sleep(time.Minute)
				synctest.Wait()
				if !pressed {
					t.Fatal("no pass checked a room")
				}
				for _, suffix := range []string{"", "-two"} {
					if got := w.volumeLevels(suffix); len(got) > 0 {
						t.Errorf("sent %v to receiver amp%s without authority", got, suffix)
					}
				}
			})
		})
	}
}

// The watch withdraws the authority while a pass is stuck in a request.
func TestADeletedDeviceEndsTheVolumeDuringAStalledPass(t *testing.T) {
	for _, key := range []string{receiverKey, controlKey, roomKey} {
		t.Run(key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.slowWrite, w.writeDelay = controlKey, 4*time.Second
				w.zone(doc{"volume": "18"})
				w.intercept = func(string, doc) int { return 409 }
				w.volume(1, 31)
				w.replace(key)
				before := len(w.volumeLevels(""))
				time.Sleep(3 * time.Second)
				synctest.Wait()
				if after := len(w.volumeLevels("")); before == 0 || after != before {
					t.Errorf("got %d attempts before the deletion and %d after", before, after-before)
				}
				time.Sleep(10 * time.Second)
			})
		})
	}
}

func TestANewSessionEndsTheVolumeDuringAStalledPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.slowWrite, w.writeDelay = controlKey, 2*time.Second
		w.zone(doc{"volume": "18"})
		w.player(doc{"session": "next", "volumeAsk": doc{"id": 1, "at": now(), "level": 31}})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(roomKey, "status.binding.session", "next")
		if got := w.volumeLevels(""); len(got) > 0 {
			t.Errorf("sent %v, which the new binding should adopt", got)
		}
	})
}

func (w *world) deliver(collection string, obj doc) {
	w.mu.Lock()
	w.watches[collection] <- doc{"type": "MODIFIED", "object": obj}
	w.mu.Unlock()
	synctest.Wait()
}

func TestALateWatchEventDoesNotBringBackAWithdrawnRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.beforeWatch(controlKey, doc{"status": doc{"player": doc{"volumeAsk": doc{"id": 1, "at": now(), "level": 31}}}})
		late := w.data[controlKey]
		w.beforeWatch(controlKey, doc{"status": doc{"player": doc{"volumeAsk": nil}}})
		// The next pass reads the withdrawal from the API server.
		w.mu.Lock()
		close(w.watches["displays"])
		delete(w.watches, "displays")
		w.mu.Unlock()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		w.deliver("playercontrols", late)
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestAReleaseFindsTheCommandThatLandedDuringIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.slowWrite, w.writeDelay = receiverKey, 300*time.Millisecond
		w.volume(1, 31)
		w.editRoom(2, doc{"mode": "Observe"})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := w.volumeLevels(""); len(got) != 1 {
			t.Fatalf("sent %v, want the command in flight", got)
		}
		w.check(receiverKey, "status.commands.volume", nil)
	})
}

// The watch delivers a press after our own patch and before its response.
func TestAPressBeforeAPatchHasItsResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.replyDelay = 100 * time.Millisecond
		w.stored = func(key string, _ doc) {
			if key == controlKey {
				w.stored = nil
				w.store(key, merge(w.data[key], doc{"status": doc{"player": doc{"inputAsk": press(1, "ensure")}}}))
			}
		}
		w.zone(doc{"volume": "18"})
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.route.input", "MPLAY")
	})
}
