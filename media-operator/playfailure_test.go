package main

import (
	"errors"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"net/http"
	"testing"
	"testing/synctest"
)

func TestAFailedPodKeepsOnlyItsOwnLastObservation(t *testing.T) {
	cases := []struct{ name, uid, position string }{
		{"same play", "play-uid", "0:04:30"},
		{"replaced play", "another-uid", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pod := playbackPod(podFailed)
			pod.Status.ContainerStatuses = []ContainerStatus{{Name: "display"}, {Name: playerContainer, State: ContainerState{Terminated: &ContainerStateTerminated{ExitCode: 1}}}}
			report := &playReport{PlayUID: tc.uid, Item: 1, Position: "0:04:30", PositionVersion: newPositionVersion}
			status := derivePlayStatus(housePlay("https://example.org/movie"), housePlayer(), nil, pod, report, resolvedPreferences{})
			mustMatch(t, status.Message, "the playback pod failed: the player exited (exit code 1)")
			mustMatch(t, status.Position, tc.position)
		})
	}
}

func TestAnEvictionReasonExplainsMissingContainerStatus(t *testing.T) {
	pod := playbackPod(podFailed)
	pod.Status.Reason = "Evicted"
	mustMatch(t, podFailureMessage(pod), "the playback pod failed: Evicted")
}

func TestAnEarlierAttemptCannotOverwriteAReplacement(t *testing.T) {
	c := newFakeCluster()
	play := statusTestPlay()
	play.Status = PlayStatus{Attempt: 2, ActivePodUID: "current", Phase: phaseRunning}
	c.plays["movie"] = play
	media := testOperator(t, c, make(chan struct{}, 1))
	err := writePlayStatus(media.client, media.view.plays.Versions, play, PlayStatus{Attempt: 1, Phase: phaseFailed})
	mustMatch(t, errors.Is(err, apiclient.ErrConflict), true)
	mustMatch(t, countMethod(c.requests, http.MethodPut), 0)
}

func TestFinalizerPatchFailuresLeaveThePlayForAnotherPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newFakeCluster()
		p := housePlay("https://example.org/movie")
		c.plays["movie"] = p
		media, broker := caughtUpOperator(t, c)
		resource := playPath("house", "movie")
		c.fails[resource] = true
		media.addPlayFinalizer(p)
		mustMatch(t, p.Metadata.hasFinalizer(playFinalizer), false)
		delete(c.fails, resource)
		media.addPlayFinalizer(p)
		mustMatch(t, p.Metadata.hasFinalizer(playFinalizer), true)
		p.Metadata.DeletionTimestamp = "2026-12-02T13:42:11Z"
		c.fails[resource] = true
		media.removePlayFinalizer(p)
		mustClearPlayTopics(t, broker, "house", "movie")
		mustMatch(t, c.plays["movie"].Metadata.hasFinalizer(playFinalizer), true)
		delete(c.fails, resource)
		media.removePlayFinalizer(p)
		mustMatch(t, c.plays["movie"], nil)
	})
}

func TestAPlayWithoutAFinalizerStillClearsBothTopics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newFakeCluster()
		media, broker := caughtUpOperator(t, c)
		media.removePlayFinalizer(housePlay("https://example.org/movie"))
		mustClearPlayTopics(t, broker, "house", "movie")
		mustMatch(t, countMethod(c.requests, http.MethodPatch), 0)
	})
}

func TestARefusedCheckpointLeavesThePodRunning(t *testing.T) {
	c := runningCluster(housePlayer())
	media := testOperator(t, c, make(chan struct{}, 1))
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:04:30", PositionVersion: newPositionVersion})
	c.fails[playPath("house", "movie")+"/status"] = true
	media.removePlayFinalizer(c.plays["movie"])
	mustMatch(t, countMethod(c.requests, http.MethodDelete), 0)
}

func TestAFailedPodReadPreventsClearingTheTopics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		media, broker := caughtUpOperator(t, cluster)
		held := cluster.handler(t)
		media.client = testAPIClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			held.ServeHTTP(w, r)
		}))
		media.removePlayFinalizer(housePlay("https://example.org/movie"))
		mustPublishNothing(t, broker)
	})
}
