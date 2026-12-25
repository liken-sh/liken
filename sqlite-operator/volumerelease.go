package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const drainLimit = mounts.MaxRelease

func (n *csiNode) NodeUnpublishVolume(ctx context.Context, req *csi.NodeUnpublishVolumeRequest) (*csi.NodeUnpublishVolumeResponse, error) {
	path := req.GetTargetPath()
	if req.GetVolumeId() == "" || n.podUID(path) == "" {
		return nil, status.Error(codes.InvalidArgument, "expected a volume_id and a kubelet CSI target_path")
	}
	op := &operation{leaving: true, done: make(chan struct{})}
	if existing, busy := n.active.LoadOrStore(path, op); busy {
		op = existing.(*operation)
		if !op.leaving {
			return nil, status.Error(codes.Aborted, "a publish is in progress at target_path")
		}
	} else {
		r, err := n.takeDown(path, req.VolumeId)
		if err != nil || r.UID == "" {
			op.err = err
			n.finish(path, op)
		} else {
			go n.release(r, op)
		}
	}
	// A kubelet RPC can be shorter than the release. Each retry joins
	// the same work and the plugin's own timeout also bounds a caller
	// without a gRPC deadline.
	wait, cancel := context.WithTimeout(ctx, drainLimit)
	defer cancel()
	select {
	case <-op.done:
		if op.err != nil {
			return nil, op.err
		}
	case <-wait.Done():
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		// The release deadline has passed even if its cleanup is delayed.
	}
	return &csi.NodeUnpublishVolumeResponse{}, nil
}

func (n *csiNode) takeDown(path, volume string) (record, error) {
	r, err := n.read(path)
	if err != nil {
		// The kubelet still identifies the target. Never guess a Database
		// UID or leave a host mount behind because its record was damaged.
		slog.Warn("Could not recover the Database UID for release", "error", err)
	}
	if r.Target != "" && r.Volume != volume {
		return record{}, status.Error(codes.FailedPrecondition, "target_path belongs to another volume")
	}
	if r.UID != "" && r.ReleaseBy.IsZero() {
		r.ReleaseBy = time.Now().Add(drainLimit)
		if err := n.save(r); err != nil {
			// A full disk must not pin the pod. Without a durable deadline
			// we cannot safely extend unpublish across a restart.
			slog.Warn("Could not save the release deadline", "error", err)
			r.UID = ""
		}
	}
	if err := n.unmount(path); err != nil {
		return record{}, status.Error(codes.Internal, err.Error())
	}
	n.holds.drop(path)
	if err := removeTarget(path); err != nil {
		return record{}, status.Error(codes.Internal, err.Error())
	}
	if r.UID == "" {
		n.forget(path)
	}
	return r, nil
}

func (n *csiNode) forget(path string) {
	if err := os.Remove(n.filename(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("Could not remove a mount record", "error", err)
	}
}

func (n *csiNode) resume(r record) {
	op := &operation{leaving: true, done: make(chan struct{})}
	n.active.Store(r.Target, op)
	go n.release(r, op)
}

func (n *csiNode) release(r record, op *operation) {
	defer n.finish(r.Target, op)
	// Keep the original deadline after a restart and cap clock rollback.
	deadline := minDeadline(r.ReleaseBy)
	ctx, cancel := context.WithDeadline(n.ctx, deadline)
	defer cancel()
	if n.cordoned(ctx) && ctx.Err() == nil {
		result, err := n.agent.Release(ctx, mounts.ReleaseRequest{DatabaseUID: r.UID, WaitSeconds: seconds(time.Until(deadline))})
		if err != nil {
			slog.Warn("Could not check for unsent edits before release", "databaseUID", r.UID, "error", err)
		} else if result.Unsent != 0 {
			slog.Warn("Left edits on the node without confirmation", "databaseUID", r.UID, "unsent", result.Unsent)
		}
	}
	if n.ctx.Err() == nil {
		n.forget(r.Target)
	}
}

func minDeadline(saved time.Time) time.Time {
	limit := time.Now().Add(drainLimit)
	if limit.Before(saved) {
		return limit
	}
	return saved
}

func (n *csiNode) cordoned(ctx context.Context) bool {
	if n.api == nil || ctx.Err() != nil {
		return false
	}
	// An outage must not turn ordinary pod termination into a long wait.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var raw []byte
	err := n.api.WithContext(ctx).RequestJSON("GET", "/api/v1/nodes/"+n.id, nil, &raw)
	var node struct{ Spec struct{ Unschedulable bool } }
	if err == nil {
		err = json.Unmarshal(raw, &node)
	}
	if err != nil {
		slog.Warn("Could not check the cordon, so the edits stay on disk", "error", err)
		return false
	}
	return node.Spec.Unschedulable
}
