package main

import (
	"io"
	"testing"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The first bind comes after the checkout has released the repository
// lock and before the node has written the volume's record.
type duringBind struct {
	mountSyscalls
	run func()
}

func (calls duringBind) Mount(source, target, filesystem string, flags uintptr, data string) error {
	if flags == unix.MS_BIND {
		calls.run()
	}
	return calls.mountSyscalls.Mount(source, target, filesystem, flags, data)
}

func TestAnInlineBindReservesItsVolumeDirectory(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	url := fileURL(remote)
	stage := stageRequest(t, "data", url, nil)
	publish := publishRequest(t, "data", url, nil)
	original := n.mounts
	n.mounts = duringBind{original, func() {
		n.mounts = original
		unstage := &csi.NodeUnstageVolumeRequest{VolumeId: "data", StagingTargetPath: stage.StagingTargetPath}
		if _, err := n.NodeUnstageVolume(t.Context(), unstage); status.Code(err) != codes.Aborted {
			t.Errorf("a concurrent unstage returned %v, want Aborted", err)
		}
		if _, err := n.NodeStageVolume(t.Context(), stage); status.Code(err) != codes.Aborted {
			t.Errorf("a concurrent stage returned %v, want Aborted", err)
		}
		if _, err := n.NodePublishVolume(t.Context(), publish); status.Code(err) != codes.Aborted {
			t.Errorf("a concurrent publish returned %v, want Aborted", err)
		}
	}}
	publishedVolume(t, n, "data", url, nil)
}

func unstageDuringMount(t *testing.T, n *node, vol *volume) error {
	t.Helper()
	_, err := n.NodeUnstageVolume(t.Context(), &csi.NodeUnstageVolumeRequest{
		VolumeId: vol.id, StagingTargetPath: vol.staging,
	})
	return err
}

func TestAStagedBindExcludesUnstageAndUnpublish(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	vol, staged := stagedVolume(t, n, "config", fileURL(remote))
	request := persistentPublish(t, staged)
	var unstageErr, unpublishErr error
	n.mounts = duringBind{n.mounts, func() {
		unstageErr = unstageDuringMount(t, n, vol)
		_, unpublishErr = n.NodeUnpublishVolume(t.Context(), &csi.NodeUnpublishVolumeRequest{
			VolumeId: vol.id, TargetPath: request.TargetPath,
		})
	}}

	if _, err := n.NodePublishVolume(t.Context(), request); err != nil {
		t.Fatalf("publishing the volume: %v", err)
	}
	if status.Code(unstageErr) != codes.Aborted {
		t.Errorf("unstage during bind returned %v, want Aborted", unstageErr)
	}
	if status.Code(unpublishErr) != codes.Aborted {
		t.Errorf("unpublish during bind returned %v, want Aborted", unpublishErr)
	}
	unpublish(t, n, vol.id, request.TargetPath)
	unstage(t, n, staged)
}

type duringUnbind struct {
	mountSyscalls
	run func()
}

func (calls duringUnbind) Unmount(target string, flags int) error {
	calls.run()
	return calls.mountSyscalls.Unmount(target, flags)
}

func TestUnpublishExcludesUnstageWhileRemovingTheMount(t *testing.T) {
	n, remote := sweepingNode(t, io.Discard)
	vol, request := stagedWriteable(t, n, "config", fileURL(remote))
	var unstageErr error
	n.mounts = duringUnbind{n.mounts, func() {
		unstageErr = unstageDuringMount(t, n, vol)
	}}

	unpublish(t, n, vol.id, request.TargetPath)
	if status.Code(unstageErr) != codes.Aborted {
		t.Errorf("unstage during unbind returned %v, want Aborted", unstageErr)
	}
	if err := unstageDuringMount(t, n, vol); err != nil {
		t.Errorf("unstage after unpublish returned %v, want success", err)
	}
}
