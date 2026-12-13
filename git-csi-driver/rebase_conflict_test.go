package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
)

func TestARebaseFailureWithoutAConflictLeavesThePushPending(t *testing.T) {
	for _, c := range []struct {
		name  string
		block func(*testing.T, *workTree)
	}{
		{"the scratch rebase cannot start", func(t *testing.T, work *workTree) {
			hook := filepath.Join(work.gitDir, "hooks", "pre-rebase")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"the mounted tree's index is locked", func(t *testing.T, work *workTree) {
			writeFiles(t, work.gitDir, map[string]string{"index.lock": ""})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, vol, remote := committedVolume(t, io.Discard, nil)
				remoteCommit(t, remote, map[string]string{"a.txt": "upstream"})
				c.block(t, vol.work)

				n.push(t.Context(), vol)

				if branch := vol.sideBranch(); branch != "" {
					t.Errorf("the volume moved to %q, want it to stay on main", branch)
				}
				if failures := eventsWithReason(t, n, reasonPushFailed); len(failures) != 2 {
					t.Errorf("the push posted %v, want a failure on the claim and the pod", failures)
				}
			})
		})
	}
}

func TestAnUntrackedWriteThatBlocksCheckoutDivergesToTheSideBranch(t *testing.T) {
	for _, path := range []string{"draft", "draft/notes.txt"} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, vol, remote := committedVolume(t, io.Discard, nil)
				remoteCommit(t, remote, map[string]string{"draft": "upstream"})
				writeFiles(t, vol.tree, map[string]string{path: "unfinished"})

				n.push(t.Context(), vol)

				if branch := vol.sideBranch(); branch != "main.config" {
					t.Errorf("the volume pushes to %q, want main.config", branch)
				}
				if got := readTree(t, vol.tree)[path]; got != "unfinished" {
					t.Errorf("the pod sees %q in %s, want its unfinished write", got, path)
				}
			})
		})
	}
}
