package main

import (
	"os"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// TestAnAgentThatEndsSaysWhy loses a watch, as when the kernel gives the agent none. The
// next run starts a new log, so the reason has to be somewhere else too.
func TestAnAgentThatEndsSaysWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	b.mayEnd = true
	b.start().use()
	check(t, os.Rename(b.path("state/mounts"), b.path("state/mounts-moved")))
	eventually(t, "the DatabaseCopy has the reason", func() bool {
		for _, e := range w.api.events.List() {
			if e.Reason == "AgentStopped" && e.InvolvedObject.Name == sqlite.CopyName("progress", "b-keeper") && strings.Contains(e.Message, "lost the watch on") {
				return true
			}
		}
		return false
	})
}
