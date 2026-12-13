package main

import (
	"io"
	"os"
	"testing"
	"testing/synctest"

	"github.com/container-storage-interface/spec/lib/go/csi"
)

func TestUnpublishCancelsAWatchWaitingForTheRepositoryLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote := sweepingNode(t, io.Discard)
		vol := armedVolume(t, n, "config", fileURL(remote), nil)
		writeFiles(t, vol.tree, map[string]string{"one.yaml": "1"})
		n.commit(t.Context(), vol, vol.policyNow())
		n.pushFailed(t.Context(), vol, "connection lost")

		// A retry fetches before pushing again. Hold the lock as the
		// sweep does while it waits to read the node's volumes.
		release := vol.work.repository.lock()
		n.credentialArrived(vol)
		synctest.Wait()

		done := make(chan error, 1)
		go func() {
			_, err := n.NodeUnpublishVolume(t.Context(), &csi.NodeUnpublishVolumeRequest{
				VolumeId: vol.id, TargetPath: vol.target,
			})
			done <- err
		}()
		synctest.Wait()
		// The final push can wait for the repository after the node
		// has released its lock and removed the mount.
		_, mountErr := os.Stat(vol.target)
		release()
		if err := <-done; err != nil {
			t.Fatalf("unpublishing the volume: %v", err)
		}
		if !os.IsNotExist(mountErr) {
			t.Errorf("checking the target during the sweep returned %v, want it removed", mountErr)
		}
		if got := git(t, remote, "show", "main:one.yaml"); got != "1" {
			t.Errorf("the final push wrote %q, want 1", got)
		}
	})
}
