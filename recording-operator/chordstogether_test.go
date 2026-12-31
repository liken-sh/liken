package main

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The two ends of the chord finder's state are written apart, so this connects control's
// one to the program. The program's clock is the one of the test.
func TestControlReadsWhatTheChordFinderSays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.splitter.says(backingLinePlaying)
		r.plays(inC, inF, inG, inA)
		var running sync.WaitGroup
		ctx, cancel := context.WithCancel(t.Context())
		feed := startChords(ctx, &running, http.RoundTripper(apiservertest.Start(t, r.program)), chordsAt{"192.0.2.12:8080", splitterAddress}, songChords{}, func() {})
		t.Cleanup(func() { cancel(); running.Wait() })
		wait(9*second + second/2)
		got := feed.take()
		if got.source != "phone" || got.now != "F" || got.next != "G" || len(got.past) != 1 || got.past[0].name != "C" {
			t.Fatalf("control heard %+v, want C, then F now, and G next", got)
		}
		if since, until := time.Since(got.from), time.Until(got.at); (since-time.Second).Abs() > 200*time.Millisecond || (until-time.Second).Abs() > 200*time.Millisecond {
			t.Errorf("F began %v ago, and G comes in %v, want about a second each", since, until)
		}
	})
}
