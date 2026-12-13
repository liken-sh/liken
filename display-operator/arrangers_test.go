package main

// These tests drive the arrangement protocol's reports through one
// placement pass: what the Display's status shows about each claim's
// arranger, and the Events a person reads when a claim gains or loses
// it. The module is the fake of placementbench_test.go, and the
// Events land in the fixture's eventstest store.

import (
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
)

// filmScreen is a screen with one claim, one pod, and three surfaces.
// Two surfaces share the app_id liken-film, and the third draws the
// controls.
type filmScreen struct {
	*placementFixture
	film string
}

func newFilmScreen(t *testing.T) filmScreen {
	t.Helper()
	fixture := newPlacementFixture(t)
	fixture.screen(labMonitor(), DisplaySpec{})
	film := fixture.prepareClaim("media", "film", filmClaimUID, "HDMI-A-1", "player-0")
	fixture.pod("media", "player-0", map[string]string{"app": "player"})
	for _, appID := range []string{"liken-film", "liken-film", "liken-display"} {
		id := fixture.surface(film, 1920, 1080)
		fixture.reports(surfaceAppIDLine(id, appID), func(state layoutState) bool {
			return state.Surfaces[id].AppID == appID
		})
	}
	fixture.record()
	return filmScreen{placementFixture: fixture, film: film}
}

func surfaceAppIDLine(id int, appID string) string {
	return layoutSurfaceAppIDEvent + " " + strconv.Itoa(id) + " " + appID
}

// reports sends one line as the layout module and waits until held
// returns true for the store's state.
func (f *placementFixture) reports(line string, held func(layoutState) bool) {
	f.t.Helper()
	f.module.send(line)
	waitForLayout(f.t, f.link.reports, line+" reaches the store", func() bool { return held(f.link.state()) })
}

// grant sends the module's report that the film claim has an arranger
// with this pid.
func (r filmScreen) grant(pid string) {
	r.t.Helper()
	r.reports(layoutArrangerEvent+" "+r.film+" "+pid, func(state layoutState) bool {
		_, held := state.Arrangers[r.film]
		return held
	})
}

func (r filmScreen) commit(name string) {
	r.t.Helper()
	r.reports(layoutArrangementEvent+" "+r.film+" 7 "+name, func(state layoutState) bool {
		return state.Arrangers[r.film].Arrangement == name
	})
}

// release sends the module's report that the arranger left. An empty
// reason sends the line with no reason, as a module that reports none
// does.
func (r filmScreen) release(reason string) {
	r.t.Helper()
	r.reports(strings.TrimSpace(layoutArrangerGoneEvent+" "+r.film+" "+reason), func(state layoutState) bool {
		_, held := state.Arrangers[r.film]
		return !held
	})
}

// record gives the pass a recorder that writes to the fixture's fake
// API server.
func (f *placementFixture) record() {
	f.pass.displays.recorder = events.New(f.t.Context(), f.client, componentName,
		events.Options{Instance: "display-operator-test", Log: io.Discard})
}

// posted returns the arranger Events about the lab screen since the
// last call. Shutdown returns after the recorder's last request, so the
// test does not wait on the clock. Then posted starts a new recorder.
func (f *placementFixture) posted() []string {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 5*time.Second)
	defer cancel()
	if err := f.pass.displays.recorder.Shutdown(ctx); err != nil {
		f.t.Fatalf("shutting down the Event recorder: %v", err)
	}
	f.record()
	var lines []string
	for _, event := range f.events.About("Display", labDisplayName()) {
		line := eventLines([]events.Event{event})[0]
		if strings.HasPrefix(event.Reason, "Arranger") && !slices.Contains(f.seen, line) {
			lines = append(lines, line)
		}
	}
	f.seen = append(f.seen, lines...)
	return lines
}

func TestTheDisplayShowsWhoArrangesEachClaim(t *testing.T) {
	room := newFilmScreen(t)
	room.grant("0")
	room.commit("credits")

	room.run()

	status := room.status(labMonitor())
	want := []DisplayArranger{{
		Claim:           "media/film",
		Region:          defaultLayoutName,
		Pods:            []string{"media/player-0"},
		Arrangement:     "credits",
		DuplicateAppIDs: []string{"liken-film"},
	}}
	if !slices.EqualFunc(status.Arrangers, want, sameArranger) {
		t.Errorf("the arrangers are %+v, want %+v", status.Arrangers, want)
	}
	var appIDs []string
	for _, surface := range status.Surfaces {
		appIDs = append(appIDs, surface.AppID)
	}
	if !slices.Equal(appIDs, []string{"liken-film", "liken-film", "liken-display"}) {
		t.Errorf("the windows have %q, want each one's app_id", appIDs)
	}
}

func sameArranger(a, b DisplayArranger) bool {
	return a.Claim == b.Claim && a.Region == b.Region && slices.Equal(a.Pods, b.Pods) &&
		a.PID == b.PID && a.Arrangement == b.Arrangement && slices.Equal(a.DuplicateAppIDs, b.DuplicateAppIDs)
}

func TestOnlyANewArrangementNameWritesTheStatus(t *testing.T) {
	room := newFilmScreen(t)
	room.grant("0")
	room.commit("credits")
	room.run()
	version := room.displays[labDisplayName()].Metadata.ResourceVersion

	room.reports(layoutArrangementEvent+" "+room.film+" 8 credits", func(layoutState) bool { return true })
	room.run()
	if now := room.displays[labDisplayName()].Metadata.ResourceVersion; now != version {
		t.Errorf("a commit of the same arrangement wrote the status (%s became %s)", version, now)
	}

	room.commit("film")
	room.run()
	if got := room.status(labMonitor()).Arrangers[0].Arrangement; got != "film" {
		t.Errorf("the arrangement is %q, want film", got)
	}
}

// A grant posts one Normal Event. A commit posts none, because commits
// follow every key press.
func TestAGrantPostsOneEventAndACommitPostsNone(t *testing.T) {
	room := newFilmScreen(t)
	room.grant("0")
	room.run()
	room.commit("credits")
	room.run()
	room.commit("film")
	room.run()

	want := []string{
		"Normal ArrangerGranted A client of claim media/film in media/player-0 arranges the claim's surfaces in region default",
	}
	if got := room.posted(); !slices.Equal(got, want) {
		t.Errorf("the Events are\n%q\nwant\n%q", got, want)
	}
}

// A client that disconnects while its pod still runs looks like a
// crash, so it posts a Warning. A release, or a disconnect after the
// pods are gone or terminating, posts a Normal Event.
func TestALostArrangerIsAWarningOnlyForADisconnectWhileItsPodRuns(t *testing.T) {
	deleting := "2026-10-27T12:00:00Z"
	const (
		lost       = "Warning ArrangerLost The arranger of claim media/film disconnected while pod media/player-0 still runs, so the claim's surfaces fill region default again"
		withPods   = "Normal ArrangerReleased The arranger of claim media/film ended with its pods, so the claim's surfaces fill region default again"
		gaveItUp   = "Normal ArrangerReleased The arranger of claim media/film released the region, so the claim's surfaces fill region default again"
		podRuns    = ""
		podDeleted = "deleting"
		podGone    = "gone"
	)
	cases := []struct {
		name   string
		reason string
		pod    string
		want   string
	}{
		{"a disconnect while the pod runs", arrangerDisconnected, podRuns, lost},
		{"a line with no reason while the pod runs", "", podRuns, lost},
		{"a release while the pod runs", arrangerReleased, podRuns, gaveItUp},
		{"a disconnect while the pod is being deleted", arrangerDisconnected, podDeleted, withPods},
		{"a disconnect after the pod is gone", arrangerDisconnected, podGone, withPods},
		{"a release after the pod is gone", arrangerReleased, podGone, gaveItUp},
	}
	pods := map[string]func(room filmScreen){
		podRuns: func(filmScreen) {},
		podDeleted: func(room filmScreen) {
			room.pods["media/player-0"].Metadata.DeletionTimestamp = &deleting
		},
		podGone: func(room filmScreen) { delete(room.pods, "media/player-0") },
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			room := newFilmScreen(t)
			room.grant("0")
			room.run()
			room.posted()

			room.release(tc.reason)
			pods[tc.pod](room)
			room.run()

			if got := room.posted(); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("the Events are\n%q\nwant\n%q", got, []string{tc.want})
			}
			if got := room.status(labMonitor()).Arrangers; len(got) != 0 {
				t.Errorf("after the release, status.arrangers is %+v, want none", got)
			}
		})
	}
}

// A compositor restart disconnects every arranger. The pass on the new
// connection posts no loss for them, because the restart has its own
// Event.
func TestARestartedCompositorPostsNoLostArranger(t *testing.T) {
	room := newFilmScreen(t)
	room.grant("0")
	room.run()
	room.posted()

	room.module.restart()
	waitForLayout(t, room.link.reports, "the link serves the second connection", room.link.moduleServing)
	room.run()

	if got := room.posted(); len(got) != 0 {
		t.Errorf("the restart posted %q, want nothing", got)
	}
	if got := room.status(labMonitor()).Arrangers; len(got) != 0 {
		t.Errorf("after the restart, status.arrangers is %+v, want none", got)
	}
}

func TestAnArrangerWithAPidShowsIt(t *testing.T) {
	room := newFilmScreen(t)
	room.grant("812")

	room.run()

	if got := room.status(labMonitor()).Arrangers[0].PID; got != 812 {
		t.Errorf("the arranger's pid is %d, want 812", got)
	}
	want := []string{
		"Normal ArrangerGranted A client of claim media/film in media/player-0 (pid 812) arranges the claim's surfaces in region default",
	}
	if got := room.posted(); !slices.Equal(got, want) {
		t.Errorf("the Events are\n%q\nwant\n%q", got, want)
	}
}
