package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The provider can write just before the API server checks our version,
// or after accepting the patch but before we see its response.
func (r *controlledRoom) duringNextApply(t *testing.T, before bool, update func()) {
	t.Helper()
	server := r.cluster.events.Around(r.cluster.handler(t))
	change := sync.OnceFunc(func() {
		update()
		version, _ := strconv.Atoi(r.control.Metadata.ResourceVersion)
		r.control.Metadata.ResourceVersion = strconv.Itoa(version + 1)
	})
	r.media.client = testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPatch || req.URL.Path != controlPath("house", "room")+"/status" {
			server.ServeHTTP(w, req)
			return
		}
		if before {
			change()
		}
		reply := httptest.NewRecorder()
		server.ServeHTTP(reply, req)
		if !before {
			change()
		}
		w.WriteHeader(reply.Code)
		_, _ = w.Write(reply.Body.Bytes())
	}))
}

func TestHeldVolumeSurvivesAConcurrentProviderReport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before bool
	}{
		{"version conflict", true},
		{"after apply", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				press(r.media, "KEY_VOLUMEDOWN", 1)
				synctest.Wait()
				r.pass()
				first := r.control.Status.Player.VolumeAsk
				mustMatch(t, first.Level, -30.5)
				press(r.media, "KEY_VOLUMEDOWN", 2)
				time.Sleep(100 * time.Millisecond)
				synctest.Wait()
				r.duringNextApply(t, tc.before, func() {
					r.control.Status.Provider.Volume.Level = first.Level
					r.control.Status.Provider.Volume.Mute = true
				})
				r.pass()
				mustMatch(t, r.player().Status.Control != nil, true)
				mustMatch(t, requestedLevel(t, r.control.Status.Player), -31)
				press(r.media, "KEY_VOLUMEDOWN", 2)
				time.Sleep(100 * time.Millisecond)
				synctest.Wait()
				r.pass()
				mustMatch(t, requestedLevel(t, r.control.Status.Player), -31.5)
				mustMatch(t, r.control.Status.Player.VolumeAsk.Mute, false)
				mustMatch(t, len(r.messages[theaterVolumeTopic()]), 5)
			})
		})
	}
}

func TestVolumeConflictRequiresTheSameBindingAndAFreshRequest(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interrupt func(*controlledRoom)
	}{
		{"control", func(r *controlledRoom) { r.control.Metadata.UID = "new" }},
		{"generation", func(r *controlledRoom) { r.player().Metadata.Generation++ }},
		{"player", func(r *controlledRoom) { r.player().Metadata.UID = "new" }},
		{"session", func(r *controlledRoom) { r.control.Status.Player.Session = "new" }},
		{"provider", func(r *controlledRoom) { r.control.Status.Provider.LeaseRef.HolderIdentity = "new" }},
		{"scale", func(r *controlledRoom) { r.control.Status.Provider.Volume.Step = 2 }},
		{"screen", func(r *controlledRoom) { r.cluster.slices[0].Spec.NodeName = "other" }},
		{"expired", func(_ *controlledRoom) { time.Sleep(5 * time.Second) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				press(r.media, "KEY_VOLUMEUP", 1)
				synctest.Wait()
				r.duringNextApply(t, true, func() {
					r.control.Status.Provider.Volume.Level = -30.5
					tc.interrupt(r)
				})
				r.pass()
				mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
			})
		})
	}
}

func TestAConcurrentLevelDoesNotHideAHandoff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interrupt func(*controlledRoom)
	}{
		{"control generation", func(r *controlledRoom) { r.control.Metadata.Generation++ }},
		{"screen", func(r *controlledRoom) { r.cluster.slices[0].Spec.NodeName = "other" }},
		{"provider withdrew", func(r *controlledRoom) { r.control.Status.Provider = nil }},
		{"session", func(r *controlledRoom) { r.control.Status.Provider.Session = "new" }},
		{"scale", func(r *controlledRoom) { r.control.Status.Provider.Volume.Max = -5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newControlRoom(t)
				r.connect()
				press(r.media, "KEY_VOLUMEUP", 1)
				synctest.Wait()
				r.duringNextApply(t, false, func() {
					r.control.Status.Provider.Volume.Level = -30.5
					tc.interrupt(r)
				})
				r.pass()
				mustMatch(t, r.player().Status.Control, nil)
			})
		})
	}
}

func TestALaterPassCannotReplayAnExpiredVolumeConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.connect()
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.duringNextApply(t, true, func() {
			time.Sleep(5 * time.Second)
			r.control.Status.Provider.Volume.Level = -31
		})
		r.pass()
		r.pass()
		mustMatch(t, r.control.Status.Player.VolumeAsk, nil)
	})
}
