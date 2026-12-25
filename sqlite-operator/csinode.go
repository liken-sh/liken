// Package plugin serves inline SQLite volumes on the kubelet's CSI socket.
package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
)

const driverName = "sqlite.liken.sh"

type csiNode struct {
	csi.UnimplementedNodeServer
	id, state, pods string
	agent           mounts.Agent
	api             *apiclient.Client
	events          *events.Recorder
	mounts          mountTable
	holds           holds
	active          sync.Map
	ctx             context.Context
	cancel          context.CancelFunc
}

func newCSINode(ctx context.Context, id, state, pods string, agent mounts.Agent, api *apiclient.Client, table mountTable) *csiNode {
	ctx, cancel := context.WithCancel(ctx)
	n := &csiNode{id: id, state: state, pods: pods, agent: agent, api: api, mounts: table, holds: holds{state: state}, ctx: ctx, cancel: cancel}
	if api != nil {
		n.events = events.New(context.WithoutCancel(ctx), api, driverName, events.Options{Instance: id})
	}
	return n
}

func (n *csiNode) close() {
	n.cancel()
	// A release may outlive its RPC, but must stop before another plugin
	// can recover the same record.
	ctx, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	n.active.Range(func(_, value any) bool {
		select {
		case <-value.(*operation).done:
			return true
		case <-ctx.Done():
			return false
		}
	})
	n.holds.close()
	if err := n.events.Shutdown(ctx); err != nil {
		slog.Warn("Could not flush pod Events", "error", err)
	}
}

type operation struct {
	leaving bool
	done    chan struct{}
	err     error
}

func (n *csiNode) finish(path string, op *operation) {
	n.active.Delete(path)
	close(op.done)
}

func (n *csiNode) copyDir(uid string) string { return filepath.Join(n.state, "copies", uid) }
