package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

func TestAForgePolicyRefusalLeavesThePushPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, vol, remote := committedVolume(t, io.Discard, nil)
		hook := filepath.Join(remote, "hooks", "pre-receive")
		if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'policy rejected this update' >&2\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		n.push(t.Context(), vol)
		if got := vol.sideBranch(); got != "" {
			t.Errorf("the volume switched to %q after the forge declined its push", got)
		}
		if abnormal, reason := vol.health(); !abnormal || !strings.Contains(reason, "policy rejected") {
			t.Errorf("the volume reported %v %q, want the policy error", abnormal, reason)
		}
	})
}

func TestAPushWithAnUncertainOutcomeFetchesBeforeSendingAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, vol, remote := committedVolume(t, io.Discard, nil)
		n.pushFailed(t.Context(), vol, "connection lost")
		before := git(t, remote, "rev-parse", "main")
		refusingGit(t, "fetch")

		n.push(t.Context(), vol)

		if got := git(t, remote, "rev-parse", "main"); got != before {
			t.Errorf("main advanced from %s to %s even though the fetch failed", before, got)
		}
		if abnormal, reason := vol.health(); !abnormal || !strings.Contains(reason, "fetch") {
			t.Errorf("the volume reported %v %q, want the fetch error", abnormal, reason)
		}
	})
}
