package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"runtime/debug"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	csiSocket = "/csi/csi.sock"
	// pluginAddress has the answer to the probes.
	pluginAddress = ":9201"
	stateDir      = "/var/lib/sqlite-operator"
	podsDir       = "/var/lib/kubelet/pods"
)

// runPlugin serves the kubelet on the node named by the downward API.
func runPlugin(ctx context.Context, nodeID string) error {
	if len(validation.IsDNS1123Subdomain(nodeID)) > 0 {
		return fmt.Errorf("invalid node name %q", nodeID)
	}
	api, err := apiclient.InCluster(apiclient.InClusterOptions{})
	if err != nil {
		slog.Warn("Cannot post Events or check the cordon", "error", err)
	}
	probes := func() (net.Listener, error) { return net.Listen("tcp", pluginAddress) }
	return plugin{node: nodeID, state: stateDir, pods: podsDir, socket: csiSocket, probes: probes, agent: mounts.NewClient(), api: api, mounts: kernel{}}.run(ctx)
}

type plugin struct {
	node, state, pods, socket string
	probes                    func() (net.Listener, error)
	agent                     mounts.Agent
	api                       *apiclient.Client
	mounts                    mountTable
}

func (p plugin) run(ctx context.Context) error {
	// Two plugins would work on the same records and the same mounts.
	release, err := lockState(ctx, p.state, "plugin")
	if err != nil {
		return err
	}
	defer release()
	n := newCSINode(ctx, p.node, p.state, p.pods, p.agent, p.api, p.mounts)
	defer n.close()
	if err := n.restore(); err != nil {
		return fmt.Errorf("restoring SQLite mounts: %w", err)
	}
	probes, err := p.probes()
	if err != nil {
		return err
	}
	l, err := listenCSI(p.socket)
	if err != nil {
		return err
	}
	ctx, end := context.WithCancel(ctx)
	defer end()
	go func() {
		probe := func(ctx context.Context) error { return probePlugin(ctx, p.socket) }
		if err := serveHTTP(ctx, probes, readiness(probe)); err != nil {
			slog.Error("Answering the probes failed", "error", err)
		}
	}()
	return serveCSI(ctx, l, n)
}

// probePlugin asks as the kubelet does, on a new connection to the socket. So
// it fails when the plugin runs and its socket is gone. Then the liveness probe
// starts the plugin again, which makes the socket.
func probePlugin(ctx context.Context, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	conn, err := grpc.NewClient("unix:"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	reply, err := csi.NewIdentityClient(conn).Probe(ctx, &csi.ProbeRequest{})
	if err != nil {
		return fmt.Errorf("asking the plugin whether it is ready: %w", err)
	}
	if !reply.GetReady().GetValue() {
		return errors.New("the plugin is not ready")
	}
	return nil
}

func listenCSI(path string) (net.Listener, error) {
	// A killed plugin can leave a socket on the host.
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("expected a CSI socket at %q", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Only the next plugin removes the name. One that ends late would remove the
	// socket of the next one, and then no volume of the node mounts.
	l.SetUnlinkOnClose(false)
	return l, nil
}

func serveCSI(ctx context.Context, l net.Listener, n *csiNode) error {
	s := grpc.NewServer(grpc.WaitForHandlers(true), grpc.MaxRecvMsgSize(128<<10), grpc.MaxConcurrentStreams(128))
	csi.RegisterIdentityServer(s, &identity{})
	csi.RegisterNodeServer(s, n)
	result := make(chan error, 1)
	go func() { result <- s.Serve(l) }()
	select {
	case err := <-result:
		s.Stop()
		return err
	case <-ctx.Done():
		// A draining kubelet can have outstanding calls. Cancel them before
		// closing SQLite connections, with a bound on gRPC shutdown.
		stopped := make(chan struct{})
		go func() { s.Stop(); close(stopped) }()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		select {
		case <-stopped:
		case <-timeout.Done():
			return timeout.Err()
		}
		select {
		case err := <-result:
			if errors.Is(err, grpc.ErrServerStopped) {
				return nil
			}
			return err
		case <-timeout.Done():
			return timeout.Err()
		}
	}
}

type identity struct {
	csi.UnimplementedIdentityServer
}

func (*identity) GetPluginInfo(context.Context, *csi.GetPluginInfoRequest) (*csi.GetPluginInfoResponse, error) {
	version := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	return &csi.GetPluginInfoResponse{Name: driverName, VendorVersion: version}, nil
}

func (*identity) GetPluginCapabilities(context.Context, *csi.GetPluginCapabilitiesRequest) (*csi.GetPluginCapabilitiesResponse, error) {
	return &csi.GetPluginCapabilitiesResponse{}, nil
}

func (*identity) Probe(context.Context, *csi.ProbeRequest) (*csi.ProbeResponse, error) {
	// Registration follows record recovery. The agent can restart independently.
	return &csi.ProbeResponse{Ready: wrapperspb.Bool(true)}, nil
}

func (n *csiNode) NodeGetInfo(context.Context, *csi.NodeGetInfoRequest) (*csi.NodeGetInfoResponse, error) {
	return &csi.NodeGetInfoResponse{NodeId: n.id}, nil
}

func (*csiNode) NodeGetCapabilities(context.Context, *csi.NodeGetCapabilitiesRequest) (*csi.NodeGetCapabilitiesResponse, error) {
	return &csi.NodeGetCapabilitiesResponse{}, nil
}
