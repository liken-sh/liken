package main

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestSessionChangeKeepsTheSameVisibleSourceThroughTakeover(t *testing.T) {
	for _, tc := range []struct {
		name          string
		active, awake bool
		claim         string
	}{
		{"playing", true, false, "media/movie"},
		{"awake", false, true, "media/idle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.status(displayKey, doc{"surfaces": []doc{{"claim": tc.claim, "region": "full"}}})
				w.player(doc{"active": tc.active, "awake": tc.awake})
				w.start()
				w.player(doc{"inputAsk": press(1, "show")})
				w.check(tvKey, "status.commands.show.display", "panel")
				w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": tc.claim})
				w.stop()

				tv, room, control := len(w.writes[tvKey]), len(w.writes[roomKey]), len(w.writes[controlKey])
				w.player(doc{"session": "next", "inputAsk": press(2, "show"), "volumeAsk": doc{"id": 3, "level": 42, "at": now()}})
				w.start()
				w.condition("Ready", "True")
				w.check(roomKey, "status.binding.session", "next")
				w.check(controlKey, "status.provider.session", "next")
				w.check(controlKey, "status.provider.leaseRef.holderIdentity", w.lease.Holder())
				w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": tc.claim})
				w.check(tvKey, "status.commands.show", nil)
				w.check(receiverKey, "status.commands.route", nil)
				w.check(receiverKey, "status.commands.volume", nil)
				if lookup(w.writes[controlKey][control], "status.provider") != nil {
					t.Fatal("the old provider was not cleared")
				}
				w.checkSourceContinuity(tv, room)
			})
		})
	}
}

func (w *world) checkSourceContinuity(tv, room int) {
	w.t.Helper()
	for _, patch := range w.writes[tvKey][tv:] {
		if _, changed := patch["status"].(doc)["sources"]; changed {
			w.t.Fatalf("takeover changed the visible source: %s", encoded(patch))
		}
	}
	for _, patch := range w.writes[roomKey][room:] {
		if _, changed := patch["status"].(doc)["binding"]; changed && lookup(patch, "status.binding.session") != "next" {
			w.t.Fatalf("takeover dropped ownership of the source: %s", encoded(patch))
		}
	}
}

func TestSessionChangeAfterLeaderElectionKeepsThePicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.status(displayKey, doc{"surfaces": []doc{{"claim": "media/movie", "region": "full"}}})
		w.player(doc{"active": true})
		w.start()
		w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": "media/movie"})
		tv, room := len(w.writes[tvKey]), len(w.writes[roomKey])
		w.stop()
		w.start()
		w.check(controlKey, "status.provider.leaseRef.holderIdentity", w.lease.Holder())
		w.player(doc{"session": "next"})
		w.checkSourceContinuity(tv, room)
		w.check(controlKey, "status.provider.session", "next")
		w.check(roomKey, "status.binding.session", "next")
		w.check(tvKey, "status.commands", nil)
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestObserveAfterSessionConflictWithdrawsTheRetainedSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.failNext(roomKey, 409)
		w.player(doc{"session": "next"})
		w.check(roomKey, "status.binding.session", "session")
		w.check(tvKey, "status.sources.panel.ready", true)
		w.editRoom(2, doc{"mode": "Observe"})
		w.condition("Observing", "True")
		w.check(tvKey, "status.sources.panel", nil)
		w.check(roomKey, "status.binding", nil)
	})
}

func TestSessionChangeChecksThePictureAheadOfTheDisplayWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		w.beforeWatch(displayKey, doc{"status": doc{"surfaces": nil}})
		w.player(doc{"session": "next"})
		w.check(roomKey, "status.binding.session", "session")
		time.Sleep(time.Second)
		synctest.Wait()
		w.check(roomKey, "status.binding.session", "next")
		w.check(tvKey, "status.sources.panel", doc{"ready": false})
	})
}

func TestSessionChangeReleasesAnInvalidOrDifferentPicture(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		change    doc
	}{
		{"asleep", controlKey, doc{"status": doc{"player": doc{"awake": false}}}},
		{"off", controlKey, doc{"status": doc{"player": doc{"power": "Off"}}}},
		{"no surface", displayKey, doc{"status": doc{"surfaces": nil}}},
		{"changed claim", displayKey, doc{"status": doc{"surfaces": []doc{{"claim": "media/movie", "region": "full"}}}}},
		{"different receiver", receiverKey, doc{"metadata": doc{"uid": "new"}}},
		{"invalid room", receiverKey, doc{"metadata": doc{"generation": 2}}},
		{"edited theater", roomKey, doc{"metadata": doc{"generation": 2}}},
		{"observe", roomKey, doc{"spec": doc{"mode": "Observe"}}},
		{"delete", roomKey, doc{"metadata": doc{"deletionTimestamp": "2000-01-01T00:00:00Z"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := studio(t)
				w.start()
				w.check(tvKey, "status.sources.panel.ready", true)
				w.stop()
				tv := len(w.writes[tvKey])
				w.player(doc{"session": "next"})
				w.change(tc.key, tc.change)
				w.start()
				if len(w.writes[tvKey]) == tv || !reflect.DeepEqual(lookup(w.writes[tvKey][tv], "status.sources"), doc{"panel": nil}) {
					t.Fatalf("expected the old source to be withdrawn, got %s", encoded(w.writes[tvKey][tv:]))
				}
			})
		})
	}
}

func TestBackKeepsTheBrowserReadyWhenPlaybackLosesItsRegion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		w.start()
		browser := doc{"claim": "media/idle", "region": "full"}
		ready := doc{"ready": true, "claim": "media/idle"}
		w.check(tvKey, "status.sources.panel", ready)
		w.status(displayKey, doc{"surfaces": []doc{browser, {"claim": "media/movie", "region": "full"}}})
		w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": "media/movie", "alternateClaim": "media/idle"})
		w.status(displayKey, doc{"surfaces": []doc{browser, {"claim": "media/movie"}}})
		w.check(tvKey, "status.sources.panel", ready)
		w.check(tvKey, "status.commands", nil)
		w.check(receiverKey, "status.commands", nil)
	})
}

func TestSessionChangeKeepsTheBrowserWhenPlaybackEndsDuringTakeover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		browser := doc{"claim": "media/idle", "region": "full"}
		w.status(displayKey, doc{"surfaces": []doc{{"claim": "media/movie", "region": "full"}, browser}})
		w.start()
		w.stop()
		tv := len(w.writes[tvKey])
		w.player(doc{"session": "next"})
		w.status(displayKey, doc{"surfaces": []doc{browser}})
		w.start()
		w.check(tvKey, "status.sources.panel", doc{"ready": true, "claim": "media/idle"})
		w.check(roomKey, "status.binding.session", "next")
		if changes := w.writes[tvKey][tv:]; len(changes) != 1 {
			t.Fatalf("expected a single source update during takeover, got %s", encoded(changes))
		}
	})
}
