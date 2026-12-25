package main

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Only the kernel's mount operations need privilege.
type table struct {
	mu                 sync.Mutex
	entries            map[string]binding
	binds              int
	bindErr, detachErr error
}

func (m *table) inspect(target *os.File) (binding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[target.Name()], nil
}

func (m *table) bind(source, target *os.File, flags uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bindErr != nil {
		return m.bindErr
	}
	id, err := identityOf(source)
	if err != nil {
		return err
	}
	if _, ok := m.entries[target.Name()]; ok {
		return errors.New("stacked mount")
	}
	m.entries[target.Name()] = binding{id, flags}
	m.binds++
	return nil
}

func (m *table) copies() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Collect(maps.Keys(m.entries)), nil
}

func (m *table) detach(target *os.File) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.detachErr != nil {
		return m.detachErr
	}
	delete(m.entries, target.Name())
	return nil
}

type localAgent struct {
	answer  mounts.MountResponse
	mount   func(context.Context, mounts.MountRequest) error
	release func(context.Context, mounts.ReleaseRequest) error
}

func (a *localAgent) Mount(ctx context.Context, r mounts.MountRequest) (mounts.MountResponse, error) {
	return a.answer, a.mount(ctx, r)
}

func (a *localAgent) Release(ctx context.Context, r mounts.ReleaseRequest) (mounts.ReleaseResponse, error) {
	return mounts.ReleaseResponse{}, a.release(ctx, r)
}

type csiWorld struct {
	*csiNode
	table  *table
	agent  *localAgent
	posted *eventstest.Events
	req    *csi.NodePublishVolumeRequest
}

func startPlugin(t *testing.T, handler http.Handler) *csiWorld {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "copies", "db-1")
	db := createCopy(t, dir)
	t.Cleanup(func() { db.Close() })
	a := &localAgent{answer: mounts.MountResponse{DatabaseUID: "db-1", Directory: dir},
		mount:   func(context.Context, mounts.MountRequest) error { return nil },
		release: func(context.Context, mounts.ReleaseRequest) error { t.Error("unexpected release"); return nil },
	}
	posted := &eventstest.Events{}
	server := apiservertest.Start(t, posted.Around(handler))
	api := apiclient.New(apiservertest.Host, server.Client(), "")
	tab := &table{entries: map[string]binding{}}
	n := newCSINode(t.Context(), "node-1", root, filepath.Join(root, "pods"), a, api, tab)
	t.Cleanup(n.close)
	check(t, n.restore())
	return &csiWorld{n, tab, a, posted, requestFor(t, n.pods, "data")}
}

func requestFor(t *testing.T, pods, volume string) *csi.NodePublishVolumeRequest {
	t.Helper()
	path := filepath.Join(pods, "pod-1", "volumes", "kubernetes.io~csi", volume, "mount")
	check(t, os.MkdirAll(filepath.Dir(path), 0755))
	return &csi.NodePublishVolumeRequest{
		VolumeId: "csi-" + volume, TargetPath: path,
		VolumeCapability: &csi.VolumeCapability{AccessType: &csi.VolumeCapability_Mount{Mount: &csi.VolumeCapability_MountVolume{}}},
		VolumeContext: map[string]string{
			"csi.storage.k8s.io/pod.name": "reader", "csi.storage.k8s.io/pod.namespace": "example",
			"csi.storage.k8s.io/pod.uid": "pod-1", "csi.storage.k8s.io/ephemeral": "true",
			"csi.storage.k8s.io/serviceAccount.name": "default", "database": "example.db", "waitForData": "1m5s",
		},
	}
}

func (w *csiWorld) publish(ctx context.Context) error {
	_, err := w.NodePublishVolume(ctx, w.req)
	return err
}

func TestInlineMount(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ro    bool
		extra uint64
	}{{"writer", false, 0}, {"reader", true, unix.MOUNT_ATTR_RDONLY}} {
		t.Run(tc.name, func(t *testing.T) {
			w := startPlugin(t, http.NotFoundHandler())
			w.req.Readonly = tc.ro
			var got mounts.MountRequest
			w.agent.mount = func(ctx context.Context, r mounts.MountRequest) error { got = r; return nil }
			check(t, w.publish(t.Context()))
			equal(t, got, mounts.MountRequest{Namespace: "example", Database: "example.db", PodUID: "pod-1", WaitForDataSeconds: 65})
			equal(t, w.table.entries[w.req.TargetPath].Flags, unix.MOUNT_ATTR_NOSUID|unix.MOUNT_ATTR_NODEV|unix.MOUNT_ATTR_NOEXEC|tc.extra)
			w.agent.mount = func(context.Context, mounts.MountRequest) error { return errors.New("agent stopped") }
			check(t, w.publish(t.Context()))
			equal(t, w.table.binds, 1)
		})
	}
}

func TestInvalidAttributes(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"namespace", "other"}, {"podUID", "another"}, {"csi.storage.k8s.io/other", "x"},
		{"database", ""}, {"database", "../bad"}, {"waitForData", "-3s"}, {"waitForData", "soon"},
		{"csi.storage.k8s.io/ephemeral", "false"}, {"csi.storage.k8s.io/pod.namespace", ""},
		{"csi.storage.k8s.io/pod.name", ""}, {"csi.storage.k8s.io/pod.uid", "different"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			w := startPlugin(t, http.NotFoundHandler())
			w.req.VolumeContext[tc.key] = tc.value
			err := w.publish(t.Context())
			equal(t, status.Code(err), codes.InvalidArgument)
			equal(t, strings.Contains(err.Error(), tc.key), true)
			equal(t, w.table.binds, 0)
		})
	}
}

func TestConflictingPublish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, http.NotFoundHandler())
		// A stalled agent must not serialize unrelated RPCs.
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		ready := make(chan struct{})
		w.agent.mount = func(ctx context.Context, _ mounts.MountRequest) error {
			select {
			case <-ready:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		done := make(chan error, 1)
		go func() { done <- w.publish(ctx) }()
		synctest.Wait()
		equal(t, status.Code(w.publish(ctx)), codes.Aborted)
		close(ready)
		select {
		case err := <-done:
			check(t, err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		check(t, w.publish(ctx))
		equal(t, w.table.binds, 1)
	})
}

func TestStaleTarget(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	check(t, w.publish(t.Context()))
	good := w.table.entries[w.req.TargetPath]
	w.table.entries[w.req.TargetPath] = binding{Flags: unix.MOUNT_ATTR_RDONLY}
	check(t, w.publish(t.Context()))
	equal(t, w.table.entries[w.req.TargetPath], good)
	delete(w.table.entries, w.req.TargetPath)
	check(t, w.publish(t.Context()))
	equal(t, w.table.binds, 3)
}

// TestTheEventNamesTheWayOutOfADeletion has a pod whose Database is being
// deleted. Its name is right, and no wait helps.
func TestTheEventNamesTheWayOutOfADeletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, http.NotFoundHandler())
		w.agent.mount = func(context.Context, mounts.MountRequest) error {
			return refusal(mounts.BeingDeleted, "The Database is being deleted")
		}
		equal(t, status.Code(w.publish(t.Context())), codes.FailedPrecondition)
		synctest.Wait()
		got := w.posted.About("Pod", "reader")
		equal(t, len(got), 1)
		equal(t, strings.Contains(got[0].Message, "Delete the workload that uses it"), true)
		equal(t, strings.Contains(got[0].Message, "Check the Database name"), false)
	})
}

func TestAgentUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startPlugin(t, http.NotFoundHandler())
		w.agent.mount = func(context.Context, mounts.MountRequest) error { return unix.ECONNREFUSED }
		equal(t, status.Code(w.publish(t.Context())), codes.Unavailable)
		synctest.Wait()
		got := w.posted.About("Pod", "reader")
		equal(t, len(got), 1)
		equal(t, got[0].InvolvedObject.UID, "pod-1")
		equal(t, got[0].InvolvedObject.Namespace, "example")
		equal(t, got[0].Type, events.TypeWarning)
		equal(t, strings.Contains(got[0].Message, "sqlite-operator-node"), true)
		w.agent.mount = func(context.Context, mounts.MountRequest) error { return nil }
		check(t, w.publish(t.Context()))
	})
}

func TestATargetOfAnotherVolume(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(w *csiWorld)
		again  codes.Code
		leaves codes.Code
	}{
		{"another volume", func(w *csiWorld) { w.req.VolumeId = "csi-other" }, codes.AlreadyExists, codes.FailedPrecondition},
		{"another Database", func(w *csiWorld) { w.req.VolumeContext["database"] = "other" }, codes.AlreadyExists, codes.OK},
		{"read-only now", func(w *csiWorld) { w.req.Readonly = true }, codes.AlreadyExists, codes.OK},
		{"no path of the kubelet", func(w *csiWorld) { w.req.TargetPath = "/etc" }, codes.InvalidArgument, codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startPlugin(t, nodeAPI(false))
			check(t, w.publish(t.Context()))
			tc.change(w)
			equal(t, status.Code(w.publish(t.Context())), tc.again)
			equal(t, w.table.binds, 1)
			equal(t, status.Code(w.leave(t.Context())), tc.leaves)
			equal(t, len(w.table.entries) == 0, tc.leaves == codes.OK)
		})
	}
}

// TestAnAnswerThatIsNoCopy has an agent that names a directory outside copies/.
func TestAnAnswerThatIsNoCopy(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	for _, answer := range []mounts.MountResponse{
		{DatabaseUID: "db-1", Directory: "/etc"},
		{DatabaseUID: "../db-1", Directory: w.copyDir("../db-1")},
		{DatabaseUID: "db-2", Directory: w.copyDir("db-2")}, // It is not there.
	} {
		w.agent.answer = answer
		equal(t, status.Code(w.publish(t.Context())), codes.Internal)
	}
	equal(t, w.table.binds, 0)
}

func TestTheEndOfAPodDuringItsMount(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	asked, goesOn := make(chan struct{}), make(chan struct{})
	w.agent.mount = func(context.Context, mounts.MountRequest) error { close(asked); <-goesOn; return nil }
	done := make(chan error, 1)
	go func() { done <- w.publish(t.Context()) }()
	<-asked
	equal(t, status.Code(w.leave(t.Context())), codes.Aborted)
	close(goesOn)
	check(t, <-done)
	check(t, w.leave(t.Context()))
	equal(t, len(w.table.entries), 0)
}
