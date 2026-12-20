package main

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func waitingPlayback() *fakeCluster {
	cluster := newFakeCluster()
	cluster.players["theater"] = housePlayer()
	cluster.plays["movie"] = housePlay("https://example.org/movie")
	return cluster
}

func TestPlaybackRecoversAfterARefusedCreateOrRead(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"Player read", playerPath("house", "theater")},
		{"pod read", podsPath("house") + "/movie-playback"},
		{"claim read", claimsPath("house") + "/movie-devices"},
		{"pod create", podsPath("house")},
		{"status update", playPath("house", "movie") + "/status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := waitingPlayback()
				cluster.fails[tc.path] = true
				media := testOperator(t, cluster, make(chan struct{}, 1))

				media.pass()
				mustMatch(t, cluster.plays["movie"].Status.Phase, "")
				delete(cluster.fails, tc.path)
				time.Sleep(recreateBackoffBase)
				media.pass()
				mustMatch(t, cluster.plays["movie"].Status.Phase, phasePending)
				mustMatch(t, len(cluster.pods), 1)
			})
		})
	}
}

func TestRetiringAPlayRetriesEachFailedDelete(t *testing.T) {
	for _, tc := range []struct {
		name, path   string
		pods, claims int
	}{
		{"pod", podsPath("house") + "/movie-playback", 1, 1},
		{"claim", claimsPath("house") + "/movie-devices", 0, 1},
		{"Play", "DELETE " + playPath("house", "movie"), 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := runningCluster(housePlayer())
			play := cluster.plays["movie"]
			play.Status.Phase = phaseFinished
			play.Spec.TTLSecondsAfterFinished = ttlSeconds(0)
			play.Metadata.Finalizers = []string{playFinalizer}
			cluster.fails[tc.path] = true
			media := testOperator(t, cluster, make(chan struct{}, 1))

			media.pass()
			mustMatch(t, len(cluster.plays), 1)
			mustMatch(t, len(cluster.pods), tc.pods)
			mustMatch(t, len(cluster.claims), tc.claims)
			delete(cluster.fails, tc.path)
			media.pass()
			mustMatch(t, len(cluster.plays), 0)
		})
	}
}

func replacedRun(t *testing.T) (*fakeCluster, *operator) {
	t.Helper()
	cluster := runningCluster(housePlayer())
	cluster.plays["movie"].Metadata.CreationTimestamp = "2026-01-01T00:00:00Z"
	cluster.plays["movie"].Metadata.Finalizers = []string{playFinalizer}
	newer := housePlay("https://example.org/next")
	newer.Metadata.Name = "next"
	newer.Metadata.CreationTimestamp = "2026-01-02T00:00:00Z"
	cluster.plays["next"] = newer
	return cluster, testOperator(t, cluster, make(chan struct{}, 1))
}

func TestSupersessionKeepsTheOldPlayUntilItsCheckpointAndDeleteSucceed(t *testing.T) {
	for _, tc := range []struct{ name, request string }{
		{"checkpoint", "PUT " + playPath("house", "movie") + "/status"}, {"delete", "DELETE " + playPath("house", "movie")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster, media := replacedRun(t)
			path := tc.request
			cluster.fails[path] = true
			media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:04:30", PositionVersion: newPositionVersion})
			media.pass()
			mustMatch(t, len(cluster.plays), 2)
			delete(cluster.fails, path)
			media.pass()
			mustMatch(t, cluster.plays["movie"], nil)
		})
	}
}

func TestPlaybackRetainsTheRunningPodWhileTheRemoteIsGone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		unseen bool
	}{
		{"watch", false}, {"delayed pod event", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := runningCluster(housePlayerWithRemote())
			cluster.unseen["movie-playback"] = tc.unseen
			media := testOperator(t, cluster, make(chan struct{}, 1))

			media.pass()
			mustMatch(t, cluster.plays["movie"].Status.Phase, phaseRunning)
			mustMatch(t, countMethod(cluster.requests, http.MethodDelete), 0)
			mustMatch(t, countMethod(cluster.requests, http.MethodPost), 0)
		})
	}
}

func TestPlaybackWaitsForAPodReadBeforeRefusingAMissingRemote(t *testing.T) {
	cluster := runningCluster(housePlayerWithRemote())
	cluster.unseen["movie-playback"] = true
	cluster.fails[podsPath("house")+"/movie-playback"] = true
	media := testOperator(t, cluster, make(chan struct{}, 1))
	err := media.reconcile(cluster.plays["movie"], nil)
	mustFail(t, err)
	mustMatch(t, cluster.plays["movie"].Status.Phase, phaseRunning)
}

func TestPlaybackDoesNotDeleteAPodWhoseClaimCannotBeRead(t *testing.T) {
	cluster := runningCluster(housePlayer())
	cluster.fails[claimsPath("house")+"/movie-devices"] = true
	media := testOperator(t, cluster, make(chan struct{}, 1))
	mustFail(t, media.reconcile(cluster.plays["movie"], nil))
	mustMatch(t, countMethod(cluster.requests, http.MethodDelete), 0)
}

func TestPlaybackAdoptsAPodThatWonTheCreateRace(t *testing.T) {
	cluster := runningCluster(housePlayer())
	held := cluster.pods["movie-playback"]
	held.Metadata.UID = "winning-pod"
	media := testOperator(t, cluster, make(chan struct{}, 1))
	pod, err := media.createPod(cluster.plays["movie"], cluster.players["theater"], cluster.claims["movie-devices"],
		resolution{Items: []string{"https://example.org/movie"}}, resolvedPreferences{}, nil)
	mustSucceed(t, err)
	mustMatch(t, pod.Metadata.UID, "winning-pod")
}

func TestPlaybackBackoffExplainsAFailureAndResetsForANewPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := runningCluster(housePlayer())
		media := testOperator(t, cluster, make(chan struct{}, 1))
		key := runKey("house", "movie")
		cluster.pods["movie-playback"].Status.Phase = podFailed
		media.recreateBackoff[key] = backoffState{count: 2, last: time.Now(), next: time.Now().Add(time.Minute)}
		media.pass()
		mustMatch(t, strings.Contains(cluster.plays["movie"].Status.Message, "growing delay"), true)
		delete(cluster.plays, "movie")
		delete(cluster.claims, "movie-devices")
		delete(cluster.pods, "movie-playback")
		media.replacements[key] = recreate{reason: "the pod failed", fault: true}
		media.pass()
		cluster.plays["movie"] = housePlay("https://example.org/new")
		media.pass()
		mustMatch(t, cluster.plays["movie"].Status.Phase, phasePending)
		mustMatch(t, len(cluster.pods), 1)
	})
}

func TestPlaybackRetriesARefusedCheckpointBeforeRecreatingAMissingPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := waitingPlayback()
		media := testOperator(t, cluster, make(chan struct{}, 1))
		media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:04:30", PositionVersion: newPositionVersion})
		statusPath := playPath("house", "movie") + "/status"
		cluster.fails[statusPath] = true
		media.pass()
		mustMatch(t, len(cluster.pods), 0)
		delete(cluster.fails, statusPath)
		media.pass()
		mustMatch(t, len(cluster.pods), 0)
		time.Sleep(recreateBackoffBase)
		media.pass()
		mustMatch(t, len(cluster.pods), 1)
	})
}

func TestPlaybackAndIdleUseTheSameDefaultClockAfterARefusal(t *testing.T) {
	cluster := waitingPlayback()
	cluster.mediaprefs[mediaPreferencesName] = &MediaPreferences{Metadata: ObjectMeta{Name: mediaPreferencesName}, Spec: MediaPreferencesSpec{TimeZone: "Europe/Paris"}}
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.idleDisplayClass = "display-draw"
	cluster.fails["POST "+podsPath("house")] = true
	media.pass()
	mustMatch(t, len(cluster.pods), 0)
	delete(cluster.fails, "POST "+podsPath("house"))
	// A new operator takes over while both pods still need creating.
	media = testOperator(t, cluster, make(chan struct{}, 1))
	media.idleDisplayClass = "display-draw"
	media.pass()
	mustMatch(t, len(cluster.pods), 2)
	display := initContainer(t, cluster.pods["movie-playback"], displayContainer)
	idle := cluster.pods["theater-idle"].Spec.Containers[0]
	mustMatch(t, envValue(display, timeZoneVariable), "Europe/Paris")
	mustMatch(t, envValue(idle, timeZoneVariable), "Europe/Paris")
}

func TestUnreadableOptionalCollectionsAndRefusedStatusDoNotStopPlayback(t *testing.T) {
	cluster := waitingPlayback()
	cluster.mediaprefs[mediaPreferencesName] = &MediaPreferences{Metadata: ObjectMeta{Name: mediaPreferencesName}}
	cluster.keymaps["gamepad"] = testKeymap()
	cluster.remotes["sofa"] = houseRemote("gamepad")
	cluster.fails[mediaPrefsPath] = true
	cluster.fails[keymapsPath] = true
	cluster.fails[playerPath("house", "theater")+"/status"] = true
	cluster.fails[remotePath("house", "sofa")+"/status"] = true
	media := testOperator(t, cluster, make(chan struct{}, 1))

	media.pass()
	mustMatch(t, cluster.plays["movie"].Status.Phase, phasePending)
	mustMatch(t, cluster.players["theater"].Status.Play, "")
	mustMatch(t, len(cluster.remotes["sofa"].Status.Conditions), 0)
	clear(cluster.fails)
	media.pass()
	mustMatch(t, cluster.players["theater"].Status.Play, "movie")
	mustMatch(t, len(cluster.remotes["sofa"].Status.Conditions), 1)
}
