package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

func TestAnHourOfPlaybackWritesOnlyOnTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wake := make(chan struct{}, 1)
		cluster, media := settledHouse(t, wake)
		pod := cluster.pods["movie-playback"]
		pod.Status.Phase = podRunning
		play := cluster.plays["movie"]
		var clock progressclock.Clock
		report := playReport{PlayUID: play.Metadata.UID, Attempt: play.Status.Attempt, Pod: pod.Metadata.UID, Item: 1, Position: "0:00:00", Duration: "2:00:00", PositionVersion: clock.Next(time.Now())}
		media.reports.fold("house", "movie", report)
		media.pass()
		media.pass()
		time.Sleep(screenGapBound)
		synctest.Wait()
		server := servedCluster(t, cluster)
		server.serve(t, sinkResource, "Sink")
		server.serve(t, televisionResource, "Television")
		media.view = watchedView(t, server, wake)
		media.reports.readPodsFrom(media.view)
		synctest.Wait()
		received(wake)
		plays := server.collections[collectionPath(playResource)]
		cluster.requests = nil
		for tick := range 360 {
			for second := range 10 {
				time.Sleep(time.Second)
				report.Position = formatPosition(float64(tick*10 + second + 1))
				report.PositionVersion = clock.Next(time.Now())
				media.reports.fold("house", "movie", report)
			}
			mustMatch(t, received(wake), false)
			media.pass()
			play = cluster.plays["movie"]
			plays.send(t, "MODIFIED", play)
			synctest.Wait()
			mustMatch(t, received(wake), false)
		}
		cached, err := media.view.Plays(media.client)
		mustSucceed(t, err)
		mustMatch(t, cached[0].Status.Position, "1:00:00")
		mustMatch(t, cached[0].Status.PositionVersion, report.PositionVersion)
		mustMatch(t, len(cluster.requests), 360)
		for _, request := range cluster.requests {
			mustMatch(t, request, "PUT "+playPath("house", "movie")+"/status")
		}
	})
}
