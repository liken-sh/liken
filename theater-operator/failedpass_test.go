package main

import (
	"log/slog"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// A pass that fails runs again after a fifth of a second for as long as the API
// server refuses its write.
func TestAPassThatFailsForTenMinutesIsLoggedOnce(t *testing.T) {
	log, before := &apiservertest.Log{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	synctest.Test(t, func(t *testing.T) {
		w := studio(t)
		refused := true
		w.intercept = func(string, doc) int {
			if refused {
				return http.StatusForbidden
			}
			return 0
		}
		w.start()
		time.Sleep(10 * time.Minute)
		w.mu.Lock()
		refused = false
		w.mu.Unlock()
		time.Sleep(5 * time.Minute)
		if lines := log.About("Reconciling theaters"); len(lines) != 2 {
			t.Errorf("the log has %q, want a line for the first failure and one for the pass that works", lines)
		}
	})
}
