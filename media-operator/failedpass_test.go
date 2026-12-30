package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// A pass runs each ten seconds, and it tries again what the API server refused.
func TestAWriteThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		cluster.plays["movie"] = housePlay("https://nas/film.mkv")
		cluster.players["theater"] = housePlayer()
		media := testOperator(t, cluster, make(chan struct{}, 1))
		failures := &apiservertest.Log{}
		media.failures = failurelog.Lines(operatorComponent, failurelog.To(failures))
		cluster.fails["PUT "+playerPath("house", "theater")+"/status"] = true
		for range time.Hour / tickInterval {
			media.pass()
			time.Sleep(tickInterval)
		}
		if lines := failures.Lines(); len(lines) != 1 || !strings.Contains(lines[0], "Player house/theater") {
			t.Errorf("the failures are %q, want one line about the Player", lines)
		}
	})
}
