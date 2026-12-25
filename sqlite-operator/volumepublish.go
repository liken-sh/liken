package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/util/validation"
)

func (n *csiNode) NodePublishVolume(ctx context.Context, req *csi.NodePublishVolumeRequest) (*csi.NodePublishVolumeResponse, error) {
	pod := podOf(req.GetVolumeContext())
	in, err := n.attributes(req, pod)
	if err != nil {
		n.warn(pod, volumeRefused, "Could not mount the volume. Check its attributes: "+err.Error())
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	path := req.TargetPath
	op := &operation{done: make(chan struct{})}
	if _, busy := n.active.LoadOrStore(path, op); busy {
		return nil, status.Error(codes.Aborted, "another operation is in progress at target_path")
	}
	defer n.finish(path, op)

	err = n.publish(ctx, req, in)
	if err == nil {
		return &csi.NodePublishVolumeResponse{}, nil
	}
	if ctx.Err() != nil {
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	if status.Code(err) != codes.Unknown {
		return nil, err
	}
	n.warn(pod, mountFailed, fmt.Sprintf("Could not mount Database %s. Check the node storage and plugin logs. %v", in.Database, err))
	return nil, status.Error(codes.Internal, err.Error())
}

func (n *csiNode) publish(ctx context.Context, req *csi.NodePublishVolumeRequest, in mounts.MountRequest) error {
	path := req.TargetPath
	old, err := n.read(path)
	if err != nil {
		return err
	}
	current, err := n.current(path)
	if err != nil {
		return err
	}
	flags := uint64(restrictions)
	if req.Readonly {
		flags |= unix.MOUNT_ATTR_RDONLY
	}
	r := record{Target: path, Volume: req.VolumeId, Database: in.Database, Namespace: in.Namespace, Pod: podOf(req.VolumeContext).Name, PodUID: in.PodUID}
	if old.Target != "" {
		if old.Volume != r.Volume || old.Database != r.Database || old.Namespace != r.Namespace {
			return status.Error(codes.AlreadyExists, "target_path belongs to a different volume or Database")
		}
		if !old.ReleaseBy.IsZero() {
			return status.Error(codes.Aborted, "the target is being unpublished")
		}
		if old.UID != "" && old.Binding.Flags&unix.MOUNT_ATTR_RDONLY != flags&unix.MOUNT_ATTR_RDONLY {
			return status.Error(codes.AlreadyExists, "target_path was published with a different read-only setting")
		}
		if old.UID != "" && old.Binding == current && current.Flags == flags {
			return n.reopen(old)
		}
		r.DataBy = old.DataBy
	}
	if in.WaitForDataSeconds > 0 {
		// A data wait can exceed a kubelet RPC. Do not start it over on retry.
		if r.DataBy.IsZero() {
			r.DataBy = time.Now().Add(time.Duration(in.WaitForDataSeconds) * time.Second)
			if old.UID == "" {
				if err := n.save(r); err != nil {
					return err
				}
			}
		}
		in.WaitForDataSeconds = seconds(time.Until(r.DataBy))
	}
	out, err := n.agent.Mount(ctx, in)
	if err != nil {
		return n.agentError(podOf(req.VolumeContext), in.Database, err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(validation.IsDNS1123Label(out.DatabaseUID)) != 0 || out.Directory != n.copyDir(out.DatabaseUID) {
		return errors.New("agent returned an invalid copy directory or Database UID")
	}
	source, err := directory(out.Directory)
	if err != nil {
		return err
	}
	defer source.Close()
	id, err := identityOf(source)
	if err != nil {
		return err
	}
	r.UID = out.DatabaseUID
	r.Binding = binding{id, flags}
	if err := n.unmount(path); err != nil {
		return err
	}
	n.holds.drop(path)
	target, err := makeTarget(path)
	if err != nil {
		return err
	}
	defer target.Close()
	if err := n.holds.acquire(path, id, out.Directory); err != nil {
		return fmt.Errorf("opening the SQLite log: %w", err)
	}
	// The agent can have moved the directory before the lock was there.
	if now, err := identityAt(out.Directory); err != nil || now != id {
		n.holds.drop(path)
		return errors.Join(errors.New("the agent moved the copy away during the mount"), err)
	}
	// Save first so even a crash immediately after move_mount is recoverable.
	if err = n.save(r); err == nil {
		err = n.mounts.bind(source, target, flags)
	}
	if err != nil {
		n.holds.drop(path)
		return fmt.Errorf("publishing %q: %w", path, err)
	}
	if out.Filling && !r.DataBy.IsZero() {
		n.warn(podOf(req.VolumeContext), stillFilling, fmt.Sprintf("The time of waitForData ended, and the copy of Database %s on this node still fills. "+
			"The pod starts, and a program can miss rows until the DatabaseCopy is Ready", in.Database))
	}
	return nil
}
