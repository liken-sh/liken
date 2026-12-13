package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
)

func watchedForDeletion(t *testing.T) (*node, string) {
	t.Helper()
	n, _ := testNode(t, io.Discard)
	remote := bareRemote(t, map[string]string{"a": "one"})
	reclaimedVolume(t, n, "config", "config", corev1.PersistentVolumeReclaimDelete)
	watchCluster(t, n, t.Context())
	return n, remote
}

func stagedForDeletion(t *testing.T) (*node, string, *volume, *csi.NodeStageVolumeRequest) {
	t.Helper()
	n, remote := watchedForDeletion(t)
	vol, req := stagedVolume(t, n, "config", fileURL(remote))
	return n, remote, vol, req
}

// Deliver the delete after the call starts but before it can fetch.
func deleteWhileWaitingForRepository(
	t *testing.T, n *node, req *csi.NodeStageVolumeRequest, call func() error,
) error {
	t.Helper()
	unlock := n.store.repository(req.VolumeContext["url"]).lock()
	done := make(chan error, 1)
	go func() { done <- call() }()
	synctest.Wait()
	deleteVolume(t, n, req.VolumeId)
	synctest.Wait()
	unlock()
	err := <-done
	synctest.Wait()
	return err
}

func TestADeleteDuringTheFirstStageReclaimsTheTreeAtUnstage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote := watchedForDeletion(t)
		req := stageRequest(t, "config", fileURL(remote), nil)

		err := deleteWhileWaitingForRepository(t, n, req, func() error {
			_, err := n.NodeStageVolume(t.Context(), req)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		treeKept(t, n, req.VolumeId, fileURL(remote), true)
		unstage(t, n, req)
		treeKept(t, n, req.VolumeId, fileURL(remote), false)
	})
}

func TestADeleteDuringRestageWaitsForUnstage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		writeFiles(t, vol.tree, map[string]string{"a": "unsaved"})
		forgetStage(n, vol.id)

		err := deleteWhileWaitingForRepository(t, n, req, func() error {
			_, err := n.NodeStageVolume(t.Context(), req)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := readTree(t, vol.tree)["a"]; got != "unsaved" {
			t.Errorf("restage left %q, want the pod's unsaved change", got)
		}
		unstage(t, n, req)
		treeKept(t, n, vol.id, fileURL(remote), false)
	})
}

func TestADeleteDuringUnstageWaitsForTheFinalPush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		driverCommit(t, n, vol, map[string]string{"a": "two"})
		// A lost reply makes the final push fetch before sending again.
		n.pushFailed(t.Context(), vol, "connection lost")

		err := deleteWhileWaitingForRepository(t, n, req, func() error {
			_, err := n.NodeUnstageVolume(t.Context(), &csi.NodeUnstageVolumeRequest{
				VolumeId: vol.id, StagingTargetPath: req.StagingTargetPath,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := git(t, remote, "show", "main:a"); got != "two" {
			t.Errorf("the remote has %q, want the final write %q", got, "two")
		}
		treeKept(t, n, vol.id, fileURL(remote), false)
	})
}

func TestADeleteDuringAFailedRestageReclaimsTheTree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		unstage(t, n, req)
		refusingGit(t, "fetch")

		err := deleteWhileWaitingForRepository(t, n, req, func() error {
			_, err := n.NodeStageVolume(t.Context(), req)
			return err
		})
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("the restage returned %v, want Unavailable", err)
		}
		treeKept(t, n, vol.id, fileURL(remote), false)
	})
}

// runGit sets a deadline for each command. Deliver watch events when
// reclaim starts reading Git, after it has read the policy file.
type duringReclaimRead struct {
	context.Context
	deliver func()
}

func (c duringReclaimRead) Deadline() (time.Time, bool) {
	c.deliver()
	return c.Context.Deadline()
}

func unstagedWithFailedPush(t *testing.T) (*node, string, *volume) {
	t.Helper()
	n, remote, vol, req := stagedForDeletion(t)
	driverCommit(t, n, vol, map[string]string{"a": "local"})
	refusingGit(t, "push")
	unstage(t, n, req)
	if got := git(t, remote, "show", "main:a"); got != "one" {
		t.Fatalf("the remote has %q after the failed push, want one", got)
	}
	return n, remote, vol
}

func checkRetainedCommit(t *testing.T, n *node, remote string, vol *volume) {
	t.Helper()
	treeKept(t, n, vol.id, fileURL(remote), true)
	if got := n.store.recordedPolicy(vol.id); got != corev1.PersistentVolumeReclaimRetain {
		t.Errorf("the recorded policy is %q, want Retain", got)
	}
	if got := git(t, vol.work.gitDir, "show", "HEAD:a"); got != "local" {
		t.Errorf("the retained commit has %q, want local", got)
	}
}

func TestRetainDuringReclaimKeepsTheLastEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		retain := sync.OnceFunc(func() {
			changePolicy(t, n, vol.id, corev1.PersistentVolumeReclaimRetain)
			deleteVolume(t, n, vol.id)
			synctest.Wait()
		})

		n.reclaimAll(duringReclaimRead{t.Context(), retain})
		// A live volume can stop reclaim before it needs Git.
		retain()

		checkRetainedCommit(t, n, remote, vol)
	})
}

func deleteWithReclaimPending(t *testing.T, n *node, id string) {
	t.Helper()
	if !n.reserveVolume(id, nil) {
		t.Fatal("the unstaged volume is still busy")
	}
	deleteVolume(t, n, id)
	synctest.Wait()
}

func TestAHandleReusedDuringReclaimKeepsTheTree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		reuse := sync.OnceFunc(func() {
			reclaimedVolume(t, n, "again", vol.id, corev1.PersistentVolumeReclaimDelete)
			synctest.Wait()
		})

		n.releaseVolume(duringReclaimRead{t.Context(), reuse}, vol.id)

		treeKept(t, n, vol.id, fileURL(remote), true)
		deleteVolume(t, n, "again")
		synctest.Wait()
		treeKept(t, n, vol.id, fileURL(remote), false)
	})
}

func TestRetainOnAReusedHandleDuringReclaimKeepsTheLastEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol := unstagedWithFailedPush(t)
		deleteWithReclaimPending(t, n, vol.id)
		reuse := sync.OnceFunc(func() {
			reclaimedVolume(t, n, "again", vol.id, corev1.PersistentVolumeReclaimRetain)
			deleteVolume(t, n, "again")
			synctest.Wait()
		})

		n.releaseVolume(duringReclaimRead{t.Context(), reuse}, vol.id)

		checkRetainedCommit(t, n, remote, vol)
	})
}

func TestRetainProtectsATreeWithAMissingIndex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		writeFiles(t, vol.tree, map[string]string{"a": "unsaved"})
		unstage(t, n, req)
		if err := os.Remove(filepath.Join(vol.work.gitDir, "index")); err != nil {
			t.Fatal(err)
		}

		changePolicy(t, n, vol.id, corev1.PersistentVolumeReclaimRetain)
		deleteVolume(t, n, vol.id)
		synctest.Wait()

		treeKept(t, n, vol.id, fileURL(remote), true)
		if got := readTree(t, vol.tree)["a"]; got != "unsaved" {
			t.Errorf("the retained tree has %q, want the pod's unsaved change", got)
		}
	})
}

func TestRetainSurvivesAPolicyFileThatCannotBeUpdated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		unstage(t, n, req)
		readOnlyDir(t, n.store.policyFile(vol.id))

		changePolicy(t, n, vol.id, corev1.PersistentVolumeReclaimRetain)
		deleteVolume(t, n, vol.id)
		synctest.Wait()

		treeKept(t, n, vol.id, fileURL(remote), true)
	})
}

func TestDeletingAnInvalidHandleLeavesTheStoredVolumeAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote, vol, req := stagedForDeletion(t)
		unstage(t, n, req)
		n.demands.deleted(t.Context(), csiVolume(vol.id+"/", driverName))
		treeKept(t, n, vol.id, fileURL(remote), true)
	})
}

func TestADeleteAfterAnInterruptedFirstCheckoutRemovesItsFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, remote := watchedForDeletion(t)
		req := stageRequest(t, "config", fileURL(remote), nil)
		refusingGit(t, "reset")
		if got := status.Code(mustFail(t, n, req)); got != codes.Internal {
			t.Fatalf("the stage returned %v, want Internal", got)
		}
		treeKept(t, n, req.VolumeId, fileURL(remote), true)

		deleteVolume(t, n, req.VolumeId)
		synctest.Wait()

		treeKept(t, n, req.VolumeId, fileURL(remote), false)
	})
}
