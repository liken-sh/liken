//go:build !pod

package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func runningHeldPlay() Play {
	play := testPlay("sample")
	play.Metadata.Finalizers = []string{progressFinalizer}
	play.Status = PlayStatus{Phase: playPhaseRunning, Position: "0:01:00"}
	return play
}

func changeWatchedPlay(cluster *fakeCluster, play Play) {
	cluster.mutex.Lock()
	cluster.plays[0] = play
	cluster.mutex.Unlock()
	cluster.announce()
}

func TestPlayWatchKeepsThePositionForDeletionWithoutWakingAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		boundHouse(cluster)
		play := runningHeldPlay()
		cluster.plays = []Play{play}
		operator, broker := operatorOnABroker(t, cluster)
		watched, wake := watchedCluster(t, cluster, nil)
		operator.watched = watched

		play.Status.Position = "0:01:10"
		play.Status.PositionVersion = "00000000000003e90000000000000000000000000000000000000001"
		play.Metadata.ResourceVersion = "2"
		changeWatchedPlay(cluster, play)
		if wokeOnceIdle(wake) {
			t.Error("a running position woke a pass")
		}
		plays, err := watched.readPlays()
		if err != nil || len(plays.Items) != 1 || plays.Items[0].Status.Position != play.Status.Position ||
			plays.Items[0].Metadata.ResourceVersion != "2" {
			t.Fatalf("cached Plays = %+v, %v, want the new position and version", plays, err)
		}

		play.Metadata.DeletionTimestamp = "2026-09-06T21:14:02Z"
		play.Metadata.ResourceVersion = "3"
		changeWatchedPlay(cluster, play)
		if !wokeOnceIdle(wake) {
			t.Fatal("deletion woke no pass")
		}
		operator.pass()
		waitForPublish(t, broker.pubs)
		message := waitForPublish(t, broker.pubs)
		var final playFinal
		if err := json.Unmarshal(message.payload, &final); err != nil {
			t.Fatal(err)
		}
		if message.topic != playFinalTopic(defaultTopicBase, testLibraryNamespace, play.Metadata.Name) ||
			final.Position != play.Status.Position || final.PositionVersion != play.Status.PositionVersion {
			t.Errorf("published %+v on %s, want the last position on the final topic", final, message.topic)
		}
	})
}

func TestPlayWatchWakesForPositionChangesThatNeedAPass(t *testing.T) {
	cases := []struct {
		name   string
		change func(before, after *Play)
	}{
		{"missing hold", func(a, b *Play) { a.Metadata.Finalizers, b.Metadata.Finalizers = nil, nil }},
		{"deleting", func(a, b *Play) {
			a.Metadata.DeletionTimestamp = "2026-09-06T21:14:02Z"
			b.Metadata.DeletionTimestamp = a.Metadata.DeletionTimestamp
		}},
		{"finished", func(a, b *Play) { a.Status.Phase, b.Status.Phase = playPhaseFinished, playPhaseFinished }},
		{"first position", func(a, _ *Play) { a.Status.Position = "" }},
		{"cleared position", func(_, b *Play) { b.Status.Position = "" }},
		{"failed", func(_, b *Play) { b.Status.Phase = playPhaseFailed }},
		{"new duration", func(_, b *Play) { b.Status.Duration = "0:12:00" }},
		{"next item", func(_, b *Play) { b.Status.Item++ }},
		{"lost hold", func(_, b *Play) { b.Metadata.Finalizers = nil }},
		{"new audience", func(_, b *Play) { b.Metadata.Annotations = map[string]string{libraryAnnotation: "series"} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				before, after := runningHeldPlay(), runningHeldPlay()
				after.Status.Position = "0:01:10"
				after.Metadata.ResourceVersion = "2"
				c.change(&before, &after)
				cluster.plays = []Play{before}
				_, wake := watchedCluster(t, cluster, nil)
				changeWatchedPlay(cluster, after)
				if !wokeOnceIdle(wake) {
					t.Error("the change woke no pass")
				}
			})
		})
	}
}

func TestPlayWatchRetriesAReleaseThatRacedAPosition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		play := runningHeldPlay()
		cluster.plays = []Play{play}
		operator, broker := operatorOnABroker(t, cluster)
		watched, wake := watchedCluster(t, cluster, nil)
		operator.watched = watched
		publishRecorded(operator, play.Metadata.Name, playRecorded{Position: play.Status.Position})

		// The store is gone. A new position reaches the watch between
		// the pass's read and its patch to release the Play.
		before := play
		play.Status.Position = "0:01:10"
		play.Status.PositionVersion = "00000000000003e90000000000000000000000000000000000000001"
		play.Metadata.ResourceVersion = "2"
		changeWatchedPlay(cluster, play)
		if wokeOnceIdle(wake) {
			t.Fatal("the position woke a pass")
		}
		operator.reconcilePlays(t.Context(), []Play{before}, nil)
		synctest.Wait()
		if got := cluster.countRequests(http.MethodPatch, "plays"); got != 1 {
			t.Errorf("sent %d patches before the retry, want one", got)
		}
		if _, held := operator.marks.recordedFor(play.Metadata.Namespace, play.Metadata.Name); !held || len(broker.pubs) != 0 {
			t.Error("the conflict cleared a retained mark")
		}
		if delay := time.Until(operator.wakeAt); delay != time.Second {
			t.Fatalf("retry in %v, want one second", delay)
		}

		time.Sleep(time.Until(operator.wakeAt))
		operator.pass()
		if cluster.heldPlays()[0].Metadata.holds(progressFinalizer) || !operator.wakeAt.IsZero() {
			t.Error("the retry should release the Play and schedule no further retry")
		}
		if !clearedTopics(t, broker, 3)[playRecordedTopic(defaultTopicBase, play.Metadata.Namespace, play.Metadata.Name)] {
			t.Error("the release left the recorded mark on the bus")
		}
	})
}

func TestVersionedPlayDoesNotFinishDuringBackoff(t *testing.T) {
	p := runningHeldPlay()
	p.Status = PlayStatus{Phase: playPhaseFailed, Attempt: 2, ActivePodUID: "second"}
	if p.ended() {
		t.Fatal("transient failure closed progress")
	}
	p.Metadata.DeletionTimestamp = "2026-09-06T21:14:02Z"
	if !p.ended() {
		t.Fatal("deletion during backoff did not close progress")
	}
}
