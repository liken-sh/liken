package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

// The first push runs before the volume has fetched the new file.
// Interrupt only the next push so an immediate retry would succeed.
func interruptRetry(t *testing.T, vol *volume) {
	t.Helper()
	hook := filepath.Join(vol.work.gitDir, "hooks", "pre-push")
	script := `#!/bin/sh
if git cat-file -e HEAD:maps/m.yaml 2>/dev/null; then
	rm "$0"
	echo "fatal: the repository was not read" >&2
	exit 1
fi
`
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("writing the pre-push hook: %v", err)
	}
}

func TestAFailedRetryLeavesTheCommitPendingOnItsBranch(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(*testing.T, *volume)
	}{
		{"fetch the branch", func(t *testing.T, _ *volume) { refusingGit(t, "fetch") }},
		{"fetch metadata", func(t *testing.T, _ *volume) { refusingGit(t, "+"+metadataRef+":"+remoteMetadataRef) }},
		{"rebase files", func(t *testing.T, _ *volume) { refusingGit(t, "rebase --quiet") }},
		{"reparent metadata", func(t *testing.T, _ *volume) { refusingGit(t, "update-ref "+metadataRef) }},
		{"send the rebased commits", interruptRetry},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n, vol, remote := committedVolume(t, io.Discard, nil)
				remoteCommit(t, remote, map[string]string{"maps/m.yaml": "m"})
				remoteRecord(t, remote, recordLine(0o600, "maps/m.yaml"))
				mark := vol.work.refCommit(t.Context(), pushedRef)
				path := os.Getenv("PATH")
				c.fail(t, vol)

				n.push(t.Context(), vol)

				if branch := vol.sideBranch(); branch != "" {
					t.Errorf("the volume pushes to %q, want main", branch)
				}
				if got := vol.work.refCommit(t.Context(), pushedRef); got != mark {
					t.Errorf("pushedRef moved to %s, want %s until the next push", got, mark)
				}
				if got, _, _ := vol.pushing(); got == 0 {
					t.Error("the volume reports no pending commits, want the pod's commit")
				}
				if abnormal, message := vol.health(); !abnormal || !strings.Contains(message, "the repository was not read") {
					t.Errorf("the health report is %v, %q, want Git's reason for the failed retry", abnormal, message)
				}
				if got := eventsWithReason(t, n, reasonPushFailed); len(got) != 2 || !strings.Contains(got[0].Message, "the repository was not read") {
					t.Errorf("the failure posted %v, want Git's reason on the claim and pod", got)
				}
				if got := eventsWithReason(t, n, reasonDiverged); len(got) != 0 {
					t.Errorf("the failure posted %v, want no divergence", got)
				}
				if got := eventsWithReason(t, n, reasonRebased); len(got) != 0 {
					t.Errorf("the failure posted %v, want no successful rebase", got)
				}
				if got := eventsWithReason(t, n, reasonPushed); len(got) != 0 {
					t.Errorf("the failure posted %v, want no successful push", got)
				}

				t.Setenv("PATH", path)
				n.push(t.Context(), vol)

				if got := git(t, remote, "show", "main:one.yaml"); got != "1" {
					t.Errorf("main has %q in one.yaml, want the pod's change", got)
				}
				if branches := strings.TrimSpace(branchesOn(t, remote)); branches != "main" {
					t.Errorf("the remote has %q, want main alone", branches)
				}
				if abnormal, message := vol.health(); abnormal {
					t.Errorf("after recovery the volume reports %q, want a healthy volume", message)
				}
			})
		})
	}
}
