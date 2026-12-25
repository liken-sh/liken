package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestServices(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	// Limit startup, calls and shutdown if the in-memory peer fails.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	listener := bufconn.Listen(128 << 10)
	done := make(chan error, 1)
	go func() { done <- serveCSI(ctx, listener, w.csiNode) }()
	conn, err := grpc.NewClient("passthrough:///csi", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	check(t, err)
	defer conn.Close()
	identity := csi.NewIdentityClient(conn)
	info, err := identity.GetPluginInfo(ctx, &csi.GetPluginInfoRequest{})
	check(t, err)
	equal(t, info.Name, "sqlite.liken.sh")
	equal(t, info.VendorVersion != "", true)
	probe, err := identity.Probe(ctx, &csi.ProbeRequest{})
	check(t, err)
	equal(t, probe.Ready.GetValue(), true)
	caps, err := identity.GetPluginCapabilities(ctx, &csi.GetPluginCapabilitiesRequest{})
	check(t, err)
	equal(t, len(caps.Capabilities), 0)
	node := csi.NewNodeClient(conn)
	details, err := node.NodeGetInfo(ctx, &csi.NodeGetInfoRequest{})
	check(t, err)
	equal(t, details.NodeId, "node-1")
	features, err := node.NodeGetCapabilities(ctx, &csi.NodeGetCapabilitiesRequest{})
	check(t, err)
	equal(t, len(features.Capabilities), 0)
	_, err = node.NodePublishVolume(ctx, w.req)
	check(t, err)
	_, err = csi.NewControllerClient(conn).ControllerGetCapabilities(ctx, &csi.ControllerGetCapabilitiesRequest{})
	equal(t, status.Code(err), codes.Unimplemented)
	cancel()
	// Bound shutdown independently of the cancelled server context.
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestListenerLeavesNonSocketsAlone(t *testing.T) {
	path := filepath.Join(shortDir(t), "csi.sock")
	check(t, os.WriteFile(path, nil, 0600))
	_, err := listenCSI(path)
	equal(t, err != nil, true)
	info, err := os.Stat(path)
	check(t, err)
	equal(t, info.Mode().IsRegular(), true)
}

func TestReady(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	socket := filepath.Join(shortDir(t), "csi.sock")
	equal(t, probePlugin(t.Context(), socket) != nil, true)
	listener, err := listenCSI(socket)
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveCSI(ctx, listener, w.csiNode) }()
	check(t, probePlugin(t.Context(), socket))
	cancel()
	check(t, <-done)
}

// TestThePluginThatEndsLate leaves the socket of the next one alone, as after a
// pod was deleted by force.
func TestThePluginThatEndsLate(t *testing.T) {
	path := filepath.Join(shortDir(t), "csi.sock")
	serve := func() (stop func()) {
		l, err := listenCSI(path)
		check(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- serveCSI(ctx, l, &csiNode{}) }()
		eventually(t, "the plugin serves", func() bool { return probePlugin(t.Context(), path) == nil })
		return func() { cancel(); check(t, <-done) }
	}
	first := serve()
	second := serve()
	first()
	check(t, probePlugin(t.Context(), path))
	second()
}

// directory is the copy that is mounted.
func (w *csiWorld) directory(t *testing.T) fileID {
	t.Helper()
	id, err := identityAt(w.agent.answer.Directory)
	check(t, err)
	return id
}

func TestAMountedCopyWithoutARecordIsLocked(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	check(t, w.publish(t.Context()))
	_, err := lockCopy(w.state, w.directory(t), exclusive)
	equal(t, errors.Is(err, unix.EAGAIN), true)
	check(t, os.WriteFile(w.filename(w.req.TargetPath), []byte("damaged"), 0o600))
	w.restart(t)
	_, err = lockCopy(w.state, w.directory(t), exclusive)
	equal(t, errors.Is(err, unix.EAGAIN), true)
	w.holds.drop(w.req.TargetPath)
	lock, err := lockCopy(w.state, w.directory(t), exclusive)
	check(t, err)
	check(t, lock.Close())
}

func TestTheMountsOfTheKernel(t *testing.T) {
	const pod = "/var/lib/kubelet/pods/pod-1/volumes/kubernetes.io~csi/data/mount"
	got := copiesIn("36 35 8:1 /state/copies/" + databaseUID + " " + pod + " rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
		"37 35 8:1 /state/kept/1800000000." + databaseUID + ".deleted " + pod + "2 rw - ext4 /dev/sda1 rw\n" +
		"38 35 8:1 /state /var/lib/sqlite-operator rw - ext4 /dev/sda1 rw\n" +
		"39 35 8:1 /pods/copies/other /other rw - ext4 /dev/sda1 rw\n40 35\n")
	equal(t, got, []string{pod, pod + "2"})
}

// TestThePluginAfterARestart has a mount of the plugin before it.
func TestThePluginAfterARestart(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	check(t, w.publish(t.Context()))
	w.close()
	probes := bufconn.Listen(128 << 10)
	socket := filepath.Join(shortDir(t), "csi.sock")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- plugin{node: "node-1", state: w.state, pods: w.pods, socket: socket, agent: w.agent, api: w.api, mounts: w.table,
			probes: func() (net.Listener, error) { return probes, nil }}.run(ctx)
	}()
	client := &http.Client{Timeout: within, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return probes.DialContext(ctx) }}}
	eventually(t, "the plugin is ready", func() bool {
		answer, err := client.Get("http://plugin/ready")
		if err != nil {
			return false
		}
		defer answer.Body.Close()
		return answer.StatusCode == http.StatusOK
	})
	conn, err := grpc.NewClient("unix:"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	check(t, err)
	defer conn.Close()
	_, err = csi.NewNodeClient(conn).NodePublishVolume(t.Context(), w.req)
	check(t, err)
	equal(t, w.table.binds, 1) // It is still the mount from before.
	cancel()
	check(t, <-done)
}
