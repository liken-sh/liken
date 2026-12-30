package main

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// Lines that nobody read would wait in the connection, and the meters would
// then show old levels. The screen has to show the highest peak of all the
// lines that it didn't get, or it hides a clip. The test's connection holds no bytes, so the
// recorder can send its last line only when the feed read all the others.
func TestTheFeedReadsEveryLevelWhileTheLoopHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const lines = 500
		recorder := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/levels" {
				http.NotFound(w, r)
				return
			}
			for line := range lines {
				_, _ = fmt.Fprintf(w, "{\"peaks\":[-%d]}\n", line+1)
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}))

		// Nothing takes the news, as when the loop of control hangs.
		_, tell := wakeups()
		feed := startFeed(t.Context(), recorder, "192.0.2.1:8080", 1, tell)
		defer feed.stop()
		synctest.Wait()

		if _, got := feed.take(); !slices.Equal(got.peaks, []float64{-1}) || got.count != lines {
			t.Errorf("the feed has the levels %v of %d lines, want the highest of all %d", got.peaks, got.count, lines)
		}
	})
}
