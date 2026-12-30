package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// lacks reports whether a path is in a collection that absent names.
func (w *world) lacks(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool { return w.absent[part] })
}

func (w *world) install(kinds ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, kind := range kinds {
		delete(w.absent, kind)
	}
}

// Someone with a receiver and no television may not install display-operator.
func TestARoomRunsWithoutTheKindsThatItDoesNotName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.change(roomKey, doc{"spec": doc{"televisionRef": nil, "displayRef": nil}})
		w.absent = map[string]bool{"televisions": true, "displays": true}
		w.start()
		time.Sleep(missingAfter)
		synctest.Wait()
		w.condition("Ready", "True")
		w.player(doc{"active": true})
		w.check(receiverKey, "status.commands.route.power", "On")
		route := w.get(receiverKey, "status.commands.route.id")
		time.Sleep(time.Hour)
		w.condition("Ready", "True")
		w.check(receiverKey, "status.commands.route.id", route)
	})
}

// A room says which kind the cluster doesn't have, and runs when it is there.
func TestARoomNamesTheKindThatIsMissing(t *testing.T) {
	cases := []struct{ kind, collection, install string }{
		{"Player", "players", "media-operator"},
		{"PlayerControl", "playercontrols", "media-operator"},
		{"Receiver", "receivers", "equipment-operator"},
		{"Television", "televisions", "equipment-operator"},
		{"Display", "displays", "display-operator"},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.absent = map[string]bool{c.collection: true}
				w.start()
				time.Sleep(missingAfter)
				synctest.Wait()
				w.condition("Ready", "False")
				ready := w.get(roomKey, "status.conditions").([]any)[0].(doc)
				if message := ready["message"].(string); ready["reason"] != "MissingReference" || !strings.Contains(message, "no "+c.kind+" kind") || !strings.Contains(message, c.install) {
					t.Errorf("Ready is %v, want MissingReference and a message that names the kind %s and %s", ready, c.kind, c.install)
				}
				w.install(c.collection)
				time.Sleep(missingRecheck + time.Minute)
				synctest.Wait()
				w.condition("Ready", "True")
			})
		})
	}
}

// An API server can answer 404 for a kind that it has, while it starts. The
// operator can have lost its Lease then, and starts at the same time. A film goes
// on through both.
func TestAFilmGoesOnThroughABriefAbsenceOfAKind(t *testing.T) {
	for _, collection := range []string{"players", "playercontrols", "receivers", "televisions", "displays"} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restart %t", collection, restart), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := studio(t)
					w.start()
					w.player(doc{"active": true})
					time.Sleep(time.Minute)
					synctest.Wait()
					w.condition("Ready", "True")
					before := w.held()

					w.lose(collection)
					if restart {
						w.stop()
						w.start()
					}
					time.Sleep(2 * time.Second)
					w.install(collection)
					for _, wait := range []time.Duration{0, time.Minute, 5 * time.Minute} {
						time.Sleep(wait)
						synctest.Wait()
						w.condition("Ready", "True")
						if after := w.held(); after != before {
							t.Errorf("the room holds %s, want %s as before the absence", after, before)
						}
					}
				})
			})
		}
	}
}

// Somebody can remove the operator of a device with its kinds while a film plays.
func TestARoomReleasesItsDevicesWhenAKindStaysAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.player(doc{"active": true})
		time.Sleep(time.Minute)
		synctest.Wait()
		w.condition("Ready", "True")

		w.lose("displays")
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		w.condition("Ready", "False")
		w.check(receiverKey, "status.commands.route", nil)

		w.install("displays")
		time.Sleep(missingRecheck + time.Minute)
		synctest.Wait()
		w.condition("Ready", "True")
	})
}

// lose makes the API server answer 404 for a kind, and ends every watch.
func (w *world) lose(kind string) {
	w.mu.Lock()
	w.absent = map[string]bool{kind: true}
	w.mu.Unlock()
	w.server.SetDown(true)
	w.server.SetDown(false)
}

// held returns what the room has asked of its devices.
func (w *world) held() string {
	return string(encoded([]any{w.get(roomKey, "status.binding"), w.get(receiverKey, "status.commands.route"), w.get(tvKey, "status.commands.power"), w.get(tvKey, "status.sources")}))
}
