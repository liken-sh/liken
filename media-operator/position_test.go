package main

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

func TestStopKeepsTheSeekInsideTheReportIntervalAndFreezesTheFade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sidecar, conn := net.Pipe()
		t.Cleanup(func() { sidecar.Close(); conn.Close() })
		go func() { _, _ = io.Copy(io.Discard, conn) }()
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		c := &commander{bus: bus, statusTopic: playStatusTopic(defaultTopicBase, "house", "movie"), grace: exitGrace, log: io.Discard}
		go c.reportOver(t.Context(), sidecar)
		writeEvent(t, conn, `{"event":"property-change","name":"time-pos","data":1200}`)
		writeEvent(t, conn, `{"event":"property-change","name":"playlist-pos","data":0}`)
		first := reportOf(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, first.Position, "0:20:00")
		time.Sleep(750 * time.Millisecond)
		writeEvent(t, conn, `{"event":"property-change","name":"time-pos","data":303}`)
		synctest.Wait()
		go c.stop("test")
		ending := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, ending.Position, "0:05:03")
		time.Sleep(300 * time.Millisecond)
		writeEvent(t, conn, `{"event":"property-change","name":"time-pos","data":304}`)
		synctest.Wait()
		time.Sleep(200 * time.Millisecond)
		conn.Close()
		last := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, last, ending)
		synctest.Wait()
		mustMatch(t, len(brokers[0].pubs), 0)
	})
}

func TestTheEndingReachesFinishedEvenWhenOfflineArrivesBeforeThePass(t *testing.T) {
	cluster := runningCluster(housePlayer())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:20:00"})
	media.pass()
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", Ended: true})
	media.reports.availability("house", "movie", false, "")
	cluster.pods["movie-playback"].Status.Phase = podSucceeded
	media.pass()
	status := cluster.plays["movie"].Status
	mustMatch(t, status.Phase, phaseFinished)
	mustMatch(t, status.Position, "0:05:03")
}

const (
	oldPositionVersion = "00000000000027100000000000000000000000000000000000000001"
	newPositionVersion = "00000000000027100000000100000000000000000000000000000001"
)

func TestAConflictPreservesANewerRewindWhileFinishing(t *testing.T) {
	api := &statusAPI{conflicts: 1, stored: *statusTestPlay()}
	api.stored.Status = PlayStatus{Phase: phaseRunning, Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion, Duration: "2:00:00"}
	desired := PlayStatus{Phase: phaseFinished, Item: 2, Position: "0:20:00", PositionVersion: oldPositionVersion, Duration: "1:30:00"}
	mustSucceed(t, writePlayStatus(testAPIClient(t, api.handler(t)), nil, statusTestPlay(), desired))
	mustMatch(t, api.stored.Status.Phase, phaseFinished)
	mustMatch(t, api.stored.Status.Item, 1)
	mustMatch(t, api.stored.Status.Duration, "2:00:00")
	mustMatch(t, api.stored.Status.Position, "0:05:03")
	mustMatch(t, api.stored.Status.PositionVersion, newPositionVersion)
}

func TestOnlyTheObservationChangesDuringPlayback(t *testing.T) {
	before := PlayStatus{Phase: phaseRunning, Item: 1, Position: "0:20:00", PositionVersion: oldPositionVersion}
	after := before
	after.Position, after.PositionVersion = "0:05:03", newPositionVersion
	mustMatch(t, onlyPositionChanged(before, after), true)
	after.ActivePodUID = "new"
	mustMatch(t, onlyPositionChanged(before, after), false)
}

func TestAReplayedSampleCannotUndoARewind(t *testing.T) {
	store, _ := newTestReports(t)
	store.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion})
	store.fold("house", "movie", playReport{Item: 1, Position: "0:20:00", PositionVersion: oldPositionVersion})
	store.fold("house", "movie", playReport{Item: 1, Position: "0:45:00", PositionVersion: "bad"})
	mustMatch(t, store.latestFor("house", "movie").Position, "0:05:03")
}

func TestIdleHandsTheLastObservationToTheBrowser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := runningCluster(housePlayer())
		media, broker := busOperator(t, cluster)
		recordPassLists(media, cluster)
		end := playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion, Ended: true}
		media.handleBusMessage(playStatusTopic(defaultTopicBase, "house", "movie"), mustEncode(t, end))
		status := mustPublishPlayerStatus(t, broker, "house", "theater")
		mustMatch(t, status.Activity, playerIdle)
		mustMatch(t, status.Clock, newPositionVersion)
		media.reports.forget(runKey("house", "movie"))
		media.publishPlayerStatus(housePlayer(), nil)
		mustPublishNothingYet(t, broker, media.bus)
	})
}

func TestATerminalObservationBypassesThePositionWriteInterval(t *testing.T) {
	cluster := runningCluster(housePlayer())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:20:00", PositionVersion: oldPositionVersion})
	media.pass()
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion})
	media.pass()
	mustMatch(t, cluster.plays["movie"].Status.Position, "0:20:00")
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion, Ended: true})
	media.pass()
	mustMatch(t, cluster.plays["movie"].Status.Position, "0:05:03")
}

func TestAReplacementStartsWithTheFreshestObservationAndItsClock(t *testing.T) {
	cluster := newFakeCluster()
	cluster.players["theater"] = housePlayer()
	play := housePlay("https://nas/film.mkv")
	cluster.plays["movie"] = play
	play.Metadata.Annotations = map[string]string{clockAnnotation: oldPositionVersion}
	media := testOperator(t, cluster, make(chan struct{}, 1))
	media.pass()
	first := cluster.pods["movie-playback"]
	mustMatch(t, envValue(initContainer(t, first, commandContainer), playClockVariable), oldPositionVersion)
	first.Status.Phase = podFailed
	media.recreateBackoff = map[string]backoffState{}
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion, PlayUID: play.Metadata.UID, Pod: first.Metadata.UID, Attempt: 1})
	media.pass()
	second := cluster.pods["movie-playback"]
	mustMatch(t, podStart(second), "0:05:03")
	mustMatch(t, envValue(initContainer(t, second, commandContainer), playClockVariable), newPositionVersion)
	status := cluster.plays["movie"].Status
	mustMatch(t, status.Attempt, 2)
	mustMatch(t, status.ActivePodUID, second.Metadata.UID)
	mustMatch(t, status.PositionVersion, newPositionVersion)
}

func TestPositionClockSurvivesContainerRestartsAndWallClockRollback(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var first, restarted positionClock
	seed := progressclock.Historical(now.Add(time.Second), "browser")
	mustSucceed(t, first.start(dir, seed))
	one, err := first.next(now)
	mustSucceed(t, err)
	two, err := first.next(now.Add(-2 * time.Second))
	mustSucceed(t, err)
	mustSucceed(t, restarted.start(dir, oldPositionVersion))
	three, err := restarted.next(now.Add(-5 * time.Second))
	mustSucceed(t, err)
	mustMatch(t, seed < one && one < two && two < three, true)
	mustMatch(t, progressclock.Acceptable(three, now), true)
}

func TestPositionClockRefusesAnInvalidSeedOrReservation(t *testing.T) {
	dir := t.TempDir()
	var c positionClock
	mustFail(t, c.start(dir, "bad"))
	mustSucceed(t, os.WriteFile(filepath.Join(dir, "progress-clock"), []byte("bad"), 0600))
	mustFail(t, c.start(dir, ""))
	mustSucceed(t, c.start(filepath.Join(dir, "gone"), ""))
	_, err := c.next(time.Now())
	mustFail(t, err)
}

func TestOnlyANewPositionChangesItsVersion(t *testing.T) {
	var sent []playReport
	cmd := &commander{log: io.Discard}
	r := playbackReporter{command: cmd, present: func(int) {}, send: func(p playReport) error { sent = append(sent, p); return nil }}
	r.change(changeOf("playlist-pos", "0"))
	r.change(changeOf("time-pos", "0"))
	r.change(changeOf("pause", "true"))
	r.change(changeOf("current-tracks/audio/lang", `"eng"`))
	r.change(changeOf("playlist-pos", "1"))
	mustMatch(t, len(sent), 4)
	mustMatch(t, sent[0].PositionVersion, "")
	mustMatch(t, sent[1].Position, "0:00:00")
	mustMatch(t, progressclock.Valid(sent[1].PositionVersion), true)
	mustMatch(t, sent[2].PositionVersion, sent[1].PositionVersion)
	mustMatch(t, sent[3].Item, 2)
	mustMatch(t, sent[3].Position, "")
	mustMatch(t, sent[3].PositionVersion, "")
}

func TestPositionCheckpointBeforePlayDeletion(t *testing.T) {
	cluster := runningCluster(housePlayer())
	media := testOperator(t, cluster, make(chan struct{}, 1))
	play := cluster.plays["movie"]
	play.Metadata.DeletionTimestamp = "2026-09-09T10:30:00Z"
	play.Status.PositionVersion, play.Status.Position = oldPositionVersion, "0:20:00"
	media.reports.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion})
	media.pass()
	mustMatch(t, cluster.plays["movie"].Status.Position, "0:05:03")
	mustMatch(t, cluster.plays["movie"].Status.PositionVersion, newPositionVersion)
}

func TestAStalePlayOrAttemptCannotReturnThePlayerToIdle(t *testing.T) {
	store, _ := newTestReports(t)
	play := housePlay("https://nas/film.mkv")
	play.Status = PlayStatus{Phase: phaseRunning, Attempt: 2, ActivePodUID: "new-pod"}
	store.assign(play, nil)
	current := playReport{PlayUID: play.Metadata.UID, Pod: "new-pod", Attempt: 2, Item: 1, Position: "0:00:05", PositionVersion: oldPositionVersion}
	store.fold("house", "movie", current)
	stale := current
	stale.Ended = true
	stale.PositionVersion = newPositionVersion
	stale.PlayUID = "prior-play"
	store.fold("house", "movie", stale)
	stale.PlayUID, stale.Attempt = play.Metadata.UID, 1
	store.fold("house", "movie", stale)
	stale.Attempt, stale.Pod = 2, "old-pod"
	store.fold("house", "movie", stale)
	mustMatch(t, store.endedFor("house", "movie"), false)
	mustMatch(t, *store.latestFor("house", "movie"), current)
}

func TestDisplayExitKeepsTheSeekEvenWithMoreChangesQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sidecar, conn := net.Pipe()
		t.Cleanup(func() { sidecar.Close(); conn.Close() })
		go func() { _, _ = io.Copy(io.Discard, conn) }()
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		c := &commander{bus: bus, availabilityTopic: playAvailabilityTopic(defaultTopicBase, "house", "movie"), statusTopic: playStatusTopic(defaultTopicBase, "house", "movie"), grace: exitGrace, log: io.Discard}
		go c.reportOver(t.Context(), sidecar)
		writeEvent(t, conn, `{"event":"property-change","name":"playlist-pos","data":0}
{"event":"property-change","name":"time-pos","data":303}
{"event":"client-message","args":["liken-exit"]}
{"event":"property-change","name":"time-pos","data":304}`)
		first := reportOf(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, first.Position, "")
		ending := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, ending.Position, "0:05:03")
		mustMatch(t, progressclock.Valid(ending.PositionVersion), true)
		c.onConnect(bus)
		waitForPublish(t, brokers[0].pubs)
		replay := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, replay, ending)
		time.Sleep(exitGrace)
		conn.Close()
		last := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, last, ending)
	})
}

func TestAnEndingWithoutANewItemSampleKeepsTheLastObservation(t *testing.T) {
	store, _ := newTestReports(t)
	store.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion})
	store.fold("house", "movie", playReport{Item: 2, Ended: true})
	mustMatch(t, store.endedFor("house", "movie"), true)
	held := store.latestFor("house", "movie")
	mustMatch(t, held.Item, 1)
	mustMatch(t, held.Position, "0:05:03")
	mustMatch(t, held.PositionVersion, newPositionVersion)
}

func TestTheLatestObservationSurvivesAnUnexpectedDisconnect(t *testing.T) {
	store, _ := newTestReports(t)
	store.fold("house", "movie", playReport{Item: 1, Position: "0:05:03", PositionVersion: newPositionVersion})
	store.availability("house", "movie", false, "")
	store.fold("house", "movie", playReport{Item: 1, Position: "0:20:00", PositionVersion: oldPositionVersion})
	mustMatch(t, store.latestFor("house", "movie").Position, "0:05:03")
}

func TestStopBetweenItemsKeepsAnUnpublishedSeek(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		c := &commander{bus: bus, statusTopic: playStatusTopic(defaultTopicBase, "house", "movie"), log: io.Discard}
		r := playbackReporter{command: c, send: c.send, present: func(int) {}}
		r.change(changeOf("time-pos", "1200"))
		r.change(changeOf("playlist-pos", "0"))
		first := reportOf(t, waitForPublish(t, brokers[0].pubs).payload)
		time.Sleep(750 * time.Millisecond)
		r.change(changeOf("time-pos", "303"))
		r.change(changeOf("playlist-pos", "1"))
		next := reportOf(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, next.Item, 2)
		mustMatch(t, next.Position, "")
		c.stop("test")
		ending := endedReport(t, waitForPublish(t, brokers[0].pubs).payload)
		mustMatch(t, ending.Item, 1)
		mustMatch(t, ending.Position, "0:05:03")
		mustMatch(t, ending.PositionVersion > first.PositionVersion, true)
	})
}
