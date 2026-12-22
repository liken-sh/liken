package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// removals returns the directories of removed work trees whose files are
// still in the store.
func removals(t *testing.T, n *node) []string {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(n.store.root, "removed-*"))
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// stuckRemoval deletes a volume whose tree has a file that the driver
// cannot delete.
func stuckRemoval(t *testing.T, n *node, vol *volume) {
	t.Helper()
	readOnlyDir(t, filepath.Join(vol.tree, "keep"))
	before := removals(t, n)
	deleteVolume(t, n, vol.id)
	synctest.Wait()
	left := removals(t, n)
	if len(left) != len(before)+1 {
		t.Fatalf("the store has the removals %v, want one more than %v", left, before)
	}
	stuck := filepath.Join(left[len(left)-1], "tree", "keep")
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
}

// A tree with some of its files gone looks to the next stage like a tree
// whose pod deleted them, and the driver would push that.
func TestARemovalThatStopsPartwayLeavesNothingToTheNextVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := &logbook{}
		n, _ := testNode(t, logs)
		remote := bareRemote(t, map[string]string{"a": "one", "keep/b": "two"})
		reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
		watchCluster(t, n, t.Context())
		vol, req := stagedVolume(t, n, "config", fileURL(remote))
		unstage(t, n, req)
		stuckRemoval(t, n, vol)
		if !strings.Contains(logs.String(), "The files of the removed work tree were not deleted") {
			t.Errorf("the log is %q, want it to report the files that stay", logs)
		}

		reclaimedVolume(t, n, "again", "config", corev1.PersistentVolumeReclaimDelete)
		synctest.Wait()
		vol, req = stagedVolume(t, n, "config", fileURL(remote))
		n.commit(t.Context(), vol, defaultPolicy())
		n.push(t.Context(), vol)
		if got := git(t, remote, "ls-tree", "-r", "--name-only", "main"); strings.TrimSpace(got) != "a\nkeep/b" {
			t.Errorf("the remote has %q, want a and keep/b", got)
		}

		// The files of the first removal are still there, and they do not
		// stop the second.
		unstage(t, n, req)
		readOnlyDir(t, filepath.Join(vol.tree, "keep"))
		deleteVolume(t, n, "again")
		synctest.Wait()
		if _, err := os.Stat(vol.directory); !os.IsNotExist(err) {
			t.Errorf("reading the volume's directory returned %v, want it gone", err)
		}
		left := removals(t, n)
		if len(left) != 2 {
			t.Fatalf("the store has the removals %v, want two", left)
		}

		n.sweepEvery = time.Minute
		go n.sweepPeriodically(t.Context())
		synctest.Wait()
		if !strings.Contains(logs.String(), "The files of an earlier removal were not deleted") {
			t.Errorf("the log is %q, want it to report the files of the earlier removals", logs)
		}
		for _, directory := range left {
			if err := os.Chmod(filepath.Join(directory, "tree", "keep"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(n.sweepEvery)
		synctest.Wait()
		if left := removals(t, n); len(left) != 0 {
			t.Errorf("after the sweep the store has the removals %v, want none", left)
		}
	})
}

func TestTheDriverDeletesAnInterruptedRemovalWhenItStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, _ := testNode(t, t.Output())
		writeFiles(t, filepath.Join(n.store.root, "removed-0123.0"), map[string]string{"tree/a": "one"})
		// A git volume's handle can have the same prefix.
		writeFiles(t, n.store.volumeDir("removed-0123.0"), map[string]string{"tree/a": "one"})

		go n.sweepPeriodically(t.Context())
		synctest.Wait()

		if left := removals(t, n); len(left) != 0 {
			t.Errorf("the store has the removals %v, want none", left)
		}
		if _, err := os.Stat(filepath.Join(n.store.volumeDir("removed-0123.0"), "tree", "a")); err != nil {
			t.Errorf("reading the volume with the same name: %v", err)
		}
	})
}

func TestTheNodeReportsAStoreItCannotReadForRemovals(t *testing.T) {
	logs := &logbook{}
	n, _ := testNode(t, logs)
	writeFiles(t, n.store.root, map[string]string{"repos/a": ""})
	unreadableDir(t, n.store.root)

	n.deleteRemovals(t.Context())

	if want := "The store was not read for the files of earlier removals"; !strings.Contains(logs.String(), want) {
		t.Errorf("the log is %q, want it to contain %q", logs, want)
	}
}
