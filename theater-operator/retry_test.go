package main

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// Fail one write before or after the API server commits it. The
// client cannot tell from a 500 whether the command is stored.
func (w *world) failNext(target string, code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.intercept = func(key string, _ doc) int {
		if key != target {
			return 0
		}
		w.intercept = nil
		return code
	}
}

func TestOneCommandThroughVersionConflictOrLostResponse(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code, attempts int
	}{{"conflict", 409, 2}, {"uncertain write", 500, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.failNext(receiverKey, tc.code)
				w.player(doc{"inputAsk": press(1, "ensure")})
				time.Sleep(time.Second)
				synctest.Wait()
				writes := w.writes[receiverKey]
				if len(writes) != tc.attempts {
					t.Fatalf("got %d attempts, want %d", len(writes), tc.attempts)
				}
				first := lookup(writes[0], "status.commands.route.id")
				w.check(receiverKey, "status.commands.route.id", first)
				w.check(roomKey, "status.commands.route.id", first)
			})
		})
	}
}

func TestNewerCommandWinsDuringConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(receiverKey, 409)
		w.player(doc{"inputAsk": press(1, "ensure")})
		w.status(receiverKey, doc{"commands": doc{"route": doc{"id": "other", "input": "OTHER"}}})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands.route.id", "other")
	})
}

func TestCleanupFailureKeepsFinalizerAndDelaysObserve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(tvKey, 409)
		w.editRoom(2, doc{"mode": "Observe"})
		w.check(roomKey, "metadata.finalizers", []string{"theater.liken.sh/control"})
		w.check(roomKey, "status.observedGeneration", 1)
		time.Sleep(time.Second)
		synctest.Wait()
		w.condition("Observing", "True")
		w.check(tvKey, "status.sources.panel", nil)
	})
}

func TestStatusConflictDoesNotResendACommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(roomKey, 409)
		w.player(doc{"active": true})
		time.Sleep(time.Second)
		synctest.Wait()
		if n := len(w.writes[receiverKey]); n != 1 {
			t.Fatalf("got %d writes, want one", n)
		}
		w.check(roomKey, "status.commands.route.id", w.get(receiverKey, "status.commands.route.id"))
	})
}

func TestWatchRecoveryAdoptsChangesDuringTheGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.server.SetDown(true)
		synctest.Wait()
		w.player(doc{"active": true, "inputAsk": press(1, "show")})
		w.server.SetDown(false)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		w.check(receiverKey, "status.commands", nil)
		w.check(tvKey, "status.commands", nil)
		w.player(doc{"inputAsk": press(2, "ensure")})
		w.check(receiverKey, "status.commands.route.input", "MPLAY")
	})
}

const roomsPath = "/apis/theater.liken.sh/v1alpha1/theaters"

func (w *world) onNextRead(target string, run func() int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onRead = func(key string) int {
		if key != target {
			return 0
		}
		w.onRead = nil
		return run()
	}
}

func TestConsistentReadRetriesOnStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.onNextRead(roomsPath, func() int { return 500 })
		w.start()
		time.Sleep(time.Second)
		synctest.Wait()
		w.condition("Ready", "True")
		w.check(tvKey, "status.commands", nil)
	})
}

func TestFailedReadRetriesOnlyTheCurrentRequest(t *testing.T) {
	for _, key := range []string{roomsPath, playerKey} {
		t.Run(key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.onNextRead(key, func() int { return 500 })
				w.player(doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")})
				w.check(tvKey, "status.commands", nil)
				time.Sleep(time.Second)
				synctest.Wait()
				w.check(tvKey, "status.commands.power.power", "Read")
			})
		})
	}
}

func TestBindingChangedBeforeCommand(t *testing.T) {
	for _, tc := range []struct {
		key, target string
		change      doc
	}{
		{roomsPath, roomKey, doc{"metadata": doc{"generation": 2}, "spec": doc{"mode": "Observe"}}},
		{controlKey, controlKey, doc{"status": doc{"player": doc{"session": "new"}}}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.onNextRead(tc.key, func() int { w.store(tc.target, merge(w.data[tc.target], tc.change)); return 0 })
				w.player(doc{"inputAsk": press(1, "show")})
				time.Sleep(time.Second)
				synctest.Wait()
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.commands", nil)
			})
		})
	}
}

// Change the object at the API server before the corresponding watch
// event reaches the controller.
func (w *world) beforeWatch(key string, changes doc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.version++
	obj := merge(w.data[key], changes)
	obj["metadata"].(doc)["resourceVersion"] = strconv.Itoa(w.version)
	w.data[key] = obj
}

func TestSourceOnlyWriteChecksTheCurrentPlayer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.status(displayKey, doc{"surfaces": nil})
		w.start()
		// The screen fell asleep, but its watch event trails the display's.
		w.beforeWatch(controlKey, doc{"status": doc{"player": doc{"awake": false}}})
		w.status(displayKey, doc{"surfaces": []doc{{"claim": "media/idle", "region": "full"}}})
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
	})
}

// The PlayerControl can change on the watch after its own read returned,
// while the check still waits for another object.
func TestAPlayerChangeDuringTheOwnershipCheckStopsAnInputCommand(t *testing.T) {
	for _, tc := range []struct {
		name   string
		player doc
	}{
		{"press withdrawn", doc{"inputAsk": nil}},
		{"screen asleep", doc{"awake": false}},
		{"new session", doc{"session": "next"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.slowRead, w.readDelay = displayKey, 50*time.Millisecond
				time.AfterFunc(20*time.Millisecond, func() {
					w.mu.Lock()
					defer w.mu.Unlock()
					w.store(controlKey, merge(w.data[controlKey], doc{"status": doc{"player": tc.player}}))
				})
				w.player(doc{"inputAsk": press(1, "ensure")})
				time.Sleep(time.Second)
				synctest.Wait()
				for _, patch := range w.writes[receiverKey] {
					if id := lookup(patch, "status.commands.route.id"); id != nil {
						t.Errorf("sent the route command %v", id)
					}
				}
			})
		})
	}
}

func TestProviderOnlyWriteChecksTheCurrentOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.beforeWatch(roomKey, doc{"spec": doc{"mode": "Observe"}})
		w.zone(doc{"volume": "18"})
		w.check(controlKey, "status.provider.volume.level", 30.5)
	})
}

func TestHomeExpiresDuringARead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.readDelay = 200 * time.Millisecond
		ask := press(1, "show")
		time.Sleep(4900 * time.Millisecond)
		w.player(doc{"inputAsk": ask})
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(tvKey, "status.commands", nil)
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestWithdrawnRequestsStayCanceledAcrossARetry(t *testing.T) {
	for _, tc := range []struct {
		field   string
		request doc
		fail    func(*world)
	}{
		{"inputAsk", doc{"action": "show"}, func(w *world) { w.onNextRead(roomsPath, func() int { return 500 }) }},
		{"volumeAsk", doc{"level": 27.0}, func(w *world) { w.failNext(receiverKey, 409) }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				tc.fail(w)
				w.player(doc{tc.field: merge(tc.request, doc{"id": 1, "at": now()})})
				w.player(doc{tc.field: nil})
				time.Sleep(time.Second)
				synctest.Wait()
				w.check(receiverKey, "status.commands", nil)
				w.check(tvKey, "status.commands", nil)
			})
		})
	}
}
