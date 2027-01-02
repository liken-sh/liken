package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const pullError = `Back-off pulling image "ghcr.io/liken-sh/plate-solver:tset": not found`

// stuckOutboxPod is the outbox pod of a reservation, whose
// plate-solver waits with a reason and a message.
func stuckOutboxPod(reservation, reason, message string) map[string]any {
	pod := podFixture(outboxName(reservation)+"-0", "outbox-0", workloadLabels(roleOutbox, reservation), false, "")
	pod["status"].(map[string]any)["initContainerStatuses"] = []any{
		map[string]any{"name": plateSolverName, "state": waitingState(reason, message)},
	}
	return pod
}

// waitingNight starts a night whose outbox pod doesn't answer, and whose
// plate-solver the node can't pull. It returns when the target m42 says so.
func waitingNight(t *testing.T) *runnerWorld {
	t.Helper()
	return waitingNightOf(t, centeringTarget(centeringOn("lab")))
}

// waitingNightOf is waitingNight with another target m42.
func waitingNightOf(t *testing.T, m42 *astrophotography.Target) *runnerWorld {
	t.Helper()
	w := centeringWorld(t, centeringOn("lab"), northOf(m42Position(), 12))
	w.outbox.set(func() { w.outbox.down = true })
	w.api.put(podsPath, stuckOutboxPod(tonight, "ImagePullBackOff", pullError))
	w.put(targetsPath, m42)
	w.put(reservationsPath, reservationIn(observatory.ReservationReady))
	waitUntil(t, func() bool { return w.imaging(t, "m42") == "False "+astrophotography.ReasonOutboxNotReady })
	return w
}

// A target waits for the outbox pod for as long as it takes, with the mount
// parked, and is imaged when the outbox pod answers.
func TestATargetWaitsForTheOutboxPodBeforeItsFirstSlew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := waitingNight(t)
		time.Sleep(3 * time.Hour)
		synctest.Wait()
		status := w.targetNow(t, "m42").Status
		if got := w.imaging(t, "m42"); got != "False OutboxNotReady" || status.Failed != nil || w.slews() != 0 {
			t.Errorf("after 3 hours Imaging is %q, status.failed is %+v, and the mount slewed %d times, want False OutboxNotReady, none, and 0", got, status.Failed, w.slews())
		}
		if got := w.imagingMessage(t, "m42"); !strings.Contains(got, "ImagePullBackOff") || !strings.Contains(got, pullError) {
			t.Errorf("the Imaging message is %q, want the kubelet's reason and message", got)
		}
		w.outbox.set(func() { w.outbox.down = false })
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		if got, want := w.eventReasons("Target", "m42"), []string{"OutboxNotReady", "Slewing", "Centering", "Exposing", "SequencesDone"}; !slices.Equal(got, want) {
			t.Errorf("the Events on the target are %q, want %q", got, want)
		}
	})
}

// Each frame needs the outbox pod's report of the outbox, so a target waits
// also when nothing asks the outbox pod for stars.
func TestATargetThatIsNotCenteredWaitsForTheOutboxPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := waitingNightOf(t, target("m42", lights(1)))
		w.outbox.set(func() { w.outbox.down = false })
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		if got, want := w.eventReasons("Target", "m42"), []string{"OutboxNotReady", "Slewing", "Exposing", "SequencesDone"}; !slices.Equal(got, want) {
			t.Errorf("the Events on the target are %q, want %q", got, want)
		}
	})
}

// An upgrade replaces the pods of the solver and of the outbox pod. The
// Solver that is Ready again first must not start a centering that has no
// outbox pod.
func TestATargetWaitsForTheOutboxPodWhileItsSolverStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringWorld(t, centeringOn("lab"), northOf(m42Position(), 12))
		w.outbox.set(func() { w.outbox.down = true })
		w.outbox.peers.set(func(f *fakePeers) { f.failures[outbox.PathExtract] = repeated(http.StatusServiceUnavailable, 1000) })
		w.api.put(podsPath, podFixture("lab-solver-0", "pod-0", workloadLabels(roleSolver, "lab"), false, ""))
		waitUntil(t, func() bool { _, err := w.o.readySolver(ns, "lab"); return err != nil })
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		waitUntil(t, func() bool { return w.imaging(t, "m42") != "" })
		w.api.put(podsPath, podFixture("lab-solver-0", "pod-0", workloadLabels(roleSolver, "lab"), true, ""))
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := w.imaging(t, "m42"); got != "False OutboxNotReady" || w.targetNow(t, "m42").Status.Failed != nil {
			t.Fatalf("Imaging is %q, want False OutboxNotReady: %s", got, w.imagingMessage(t, "m42"))
		}
		w.outbox.set(func() { w.outbox.down = false })
		w.outbox.peers.set(func(f *fakePeers) { f.failures[outbox.PathExtract] = nil })
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False SequencesDone" })
		if got := w.targetNow(t, "m42").Status.Centering; got == nil || got.Rounds != 1 {
			t.Errorf("status.centering is %+v, want one round", got)
		}
	})
}

// Each write of the condition wakes the runner. An error whose text is
// new on each try must not make it ask, write, and ask again with no
// pause. The outbox pod answers after 100 refusals, so such a loop ends the
// wait early and this test fails.
func TestAnErrorThatChangesDoesNotEndThePauseBetweenTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := centeringWorld(t, centeringOn("lab"))
		w.outbox.set(func() { w.outbox.refusals = 100 })
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		waitUntil(t, func() bool { return w.imaging(t, "m42") != "" })
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got, tries := w.imaging(t, "m42"), len(w.outbox.requestHosts()); got != "False OutboxNotReady" || tries > 25 {
			t.Errorf("after 10 minutes Imaging is %q and the outbox pod got %d requests, want False OutboxNotReady and one request every 30 seconds", got, tries)
		}
	})
}

// The message follows the pod, so it names the fault that is there now.
func TestTheWaitForTheOutboxPodSaysWhatThePodWaitsFor(t *testing.T) {
	cases := []struct {
		name string
		pod  map[string]any
		want string
	}{
		{"no node fits", podFixture(outboxName(tonight)+"-0", "outbox-0", workloadLabels(roleOutbox, tonight), false, "0/1 nodes are available"), "0/1 nodes are available"},
		{"the kubelet gives no reason", stuckOutboxPod(tonight, "PodInitializing", ""), "503 Service Unavailable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := waitingNight(t)
				w.api.put(podsPath, c.pod)
				waitUntil(t, func() bool { return strings.Contains(w.imagingMessage(t, "m42"), c.want) })
			})
		})
	}
}

// The operator has no image for the outbox pod, so there is no pod whose status
// could say what is wrong.
func TestATargetSaysThatTheOutboxPodHasNoImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.configure = withoutImages
		w.outbox.set(func() { w.outbox.down = true })
		w.put(targetsPath, target("m42", lights(1)))
		w.put(reservationsPath, reservationIn(observatory.ReservationReady))
		w.start(t)
		waitUntil(t, func() bool { return w.imaging(t, "m42") == "False "+astrophotography.ReasonOutboxNotReady })
		if got := w.imagingMessage(t, "m42"); !strings.Contains(got, framesImageVariable) {
			t.Errorf("the Imaging message is %q, want the variable %s", got, framesImageVariable)
		}
	})
}

func TestAChangeDuringTheWaitForTheOutboxPod(t *testing.T) {
	cases := []struct {
		name   string
		change func(*runnerWorld)
		want   string
	}{
		{"the target is suspended", func(w *runnerWorld) {
			x := w.targetNow(w.t, "m42")
			x.Spec.Suspend = true
			w.put(targetsPath, x)
		}, "False Suspended"},
		{"the Solver is deleted", func(w *runnerWorld) {
			w.api.remove(solversPath, ns, "lab")
		}, "False OutboxNotReady"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := waitingNight(t)
				c.change(w)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				if got := w.imaging(t, "m42"); got != c.want {
					t.Errorf("Imaging is %q, want %q", got, c.want)
				}
			})
		})
	}
}
