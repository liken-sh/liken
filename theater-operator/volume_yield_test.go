package main

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// landings records when the receiver and the TV get each kind of command
// other than volume. The TV answers a power read after 45 ms.
func (w *world) landings() map[string]time.Time {
	landed := map[string]time.Time{}
	following := w.stored
	w.stored = func(key string, patch doc) {
		following(key, patch)
		for _, kind := range []string{"route", "power", "show"} {
			command, _ := lookup(patch, "status.commands."+kind).(doc)
			if key == roomKey || command == nil {
				continue
			}
			action := fmt.Sprint(command["power"])
			landed[kind+" "+action] = time.Now()
			if action == "Read" {
				time.AfterFunc(45*time.Millisecond, func() {
					w.mu.Lock()
					defer w.mu.Unlock()
					w.store(key, merge(w.data[key], doc{"status": doc{"results": doc{"power": doc{"id": command["id"], "result": "Sent", "power": "On"}}}}))
				})
			}
		}
	}
	return landed
}

func (w *world) holdHalfSteps(count int) {
	for i := range count {
		w.player(doc{"volumeAsk": doc{"id": i + 1, "at": now(), "level": 30.5 + float64(i)/2}})
		time.Sleep(100 * time.Millisecond)
	}
}

// pressDuring makes a press 0.9 s into a hold of the given length, and
// returns how long each command took to land and the volume commands.
func pressDuring(t *testing.T, changes func() doc, latency, phase time.Duration, repeats int) (map[string]time.Duration, []volumeCommandSeen) {
	took := map[string]time.Duration{}
	var volumes []volumeCommandSeen
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		seen := w.amplifier(receiverKey)
		landed := w.landings()
		w.latency(latency)
		pressed := time.Now().Add(900*time.Millisecond + phase)
		time.AfterFunc(time.Until(pressed), func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.store(controlKey, merge(w.data[controlKey], doc{"status": doc{"player": changes()}}))
		})
		w.holdHalfSteps(repeats)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		for command, at := range landed {
			took[command] = at.Sub(pressed)
		}
		volumes = *seen
	})
	return took, volumes
}

func TestAPressDuringAHeldVolumeKeyReachesItsDevices(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changes func() doc
		want    []string
	}{
		{"input", func() doc { return doc{"inputAsk": press(1, "show")} }, []string{"route <nil>", "show <nil>"}},
		{"off", func() doc { return doc{"power": "Off", "awake": false, "powerAsk": press(1, "off")} }, []string{"route Standby", "power Standby"}},
	} {
		for _, latency := range []time.Duration{40, 60, 100} {
			for _, phase := range []time.Duration{0, 35, 70} {
				t.Run(fmt.Sprintf("%s at %dms, phase %dms", tc.name, latency, phase), func(t *testing.T) {
					latency, phase := latency*time.Millisecond, phase*time.Millisecond
					normal, _ := pressDuring(t, tc.changes, latency, phase, 0)
					held, volumes := pressDuring(t, tc.changes, latency, phase, 60)
					for _, command := range tc.want {
						at, ok := held[command]
						if !ok || at > normal[command]+time.Second {
							t.Errorf("%q landed: %t after %s, and %s without a held key", command, ok, at, normal[command])
						}
					}
					if gap := longestGap(volumes); gap > 1500*time.Millisecond {
						t.Errorf("the volume stopped for %s", gap)
					}
					if last := volumes[len(volumes)-1].level; last != 60 {
						t.Errorf("the volume ended at %g, want 60", last)
					}
				})
			}
		}
	}
}

func TestTheVolumeResumesWhenAPressCannotBeSent(t *testing.T) {
	refuse := func(w *world) {
		w.intercept = func(key string, _ doc) int {
			if key == tvKey {
				return 409
			}
			return 0
		}
	}
	for _, tc := range []struct {
		name     string
		obstruct func(*world)
		limit    time.Duration
	}{
		{"refused until it expires", refuse, 5500 * time.Millisecond},
		{"stuck in one request", func(w *world) { w.slowWrite, w.writeDelay = tvKey, 20*time.Second }, 5500 * time.Millisecond},
		{"room unreadable", func(w *world) {
			w.onRead = func(key string) int {
				if key == roomsPath {
					return 500
				}
				return 0
			}
		}, 5500 * time.Millisecond},
		{"withdrawn", func(w *world) {
			refuse(w)
			time.AfterFunc(time.Second, func() {
				w.mu.Lock()
				defer w.mu.Unlock()
				w.store(controlKey, merge(w.data[controlKey], doc{"status": doc{"player": doc{"inputAsk": nil}}}))
			})
		}, 1500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				seen := w.amplifier(receiverKey)
				tc.obstruct(w)
				w.player(doc{"inputAsk": press(1, "show")})
				w.volume(1, 30)
				pressed := time.Now()
				w.holdHalfSteps(79)
				time.Sleep(30 * time.Second)
				synctest.Wait()
				if len(*seen) == 0 {
					t.Fatal("the volume never moved")
				}
				if wait := (*seen)[0].at.Sub(pressed); wait > tc.limit {
					t.Errorf("the volume waited %s for the press", wait)
				}
				if gap := longestGap(*seen); gap > tc.limit {
					t.Errorf("the volume stopped for %s", gap)
				}
				w.check(receiverKey, "status.commands.volume.level", 69.5)
			})
		})
	}
}

func TestARoomControlledAgainAfterAStuckPressMovesItsVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(tvKey, 409)
		w.player(doc{"inputAsk": press(1, "show")})
		w.editRoom(2, doc{"mode": "Observe"})
		time.Sleep(time.Second)
		w.editRoom(3, doc{"mode": "Control"})
		time.Sleep(time.Second)
		w.volume(1, 31)
		w.check(receiverKey, "status.commands.volume.level", 31)
	})
}

// A source report has no command to wait for, but the volume still has to
// make room for it. Otherwise the CEC adapter would keep announcing a
// picture that is gone until the key comes up.
func TestASourceChangeDuringAHeldVolumeKeyReachesTheTV(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		status    doc
	}{
		{"surface gone", displayKey, doc{"surfaces": nil}},
		{"screen dark", controlKey, doc{"player": doc{"awake": false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				seen := w.amplifier(receiverKey)
				var landed time.Time
				following := w.stored
				w.stored = func(key string, patch doc) {
					following(key, patch)
					if key == tvKey && lookup(patch, "status.sources") != nil {
						landed = time.Now()
					}
				}
				w.latency(60 * time.Millisecond)
				changed := time.Now().Add(900 * time.Millisecond)
				time.AfterFunc(time.Until(changed), func() {
					w.mu.Lock()
					defer w.mu.Unlock()
					w.store(tc.key, merge(w.data[tc.key], doc{"status": tc.status}))
				})
				w.holdHalfSteps(60)
				time.Sleep(4 * time.Second)
				synctest.Wait()
				if took := landed.Sub(changed); took < 0 || took > time.Second {
					t.Errorf("the source report took %s", took)
				}
				if last := (*seen)[len(*seen)-1].level; last != 60 {
					t.Errorf("the volume ended at %g, want 60", last)
				}
			})
		})
	}
}
