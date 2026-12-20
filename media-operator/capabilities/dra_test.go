package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
	regv1 "k8s.io/kubelet/pkg/apis/pluginregistration/v1"
)

func TestAPrepareReturnsAnEntryWithNoDeviceForEachClaim(t *testing.T) {
	resp, err := draPlugin{}.NodePrepareResources(context.Background(), &drav1.NodePrepareResourcesRequest{
		Claims: []*drav1.Claim{
			{Namespace: "media", Name: "worker-gpu", Uid: "uid-1"},
			{Namespace: "jellyfin", Name: "transcode", Uid: "uid-2"},
		},
	})
	if err != nil {
		t.Fatalf("NodePrepareResources: %v", err)
	}
	if len(resp.Claims) != 2 {
		t.Fatalf("claims = %v, want an entry for each", resp.Claims)
	}
	for uid, claim := range resp.Claims {
		if claim.Error != "" || len(claim.Devices) != 0 {
			t.Errorf("claim %s = %+v, want no error and no device", uid, claim)
		}
	}
}

func TestAnUnprepareSucceedsForEachClaim(t *testing.T) {
	resp, err := draPlugin{}.NodeUnprepareResources(context.Background(), &drav1.NodeUnprepareResourcesRequest{
		Claims: []*drav1.Claim{{Namespace: "media", Name: "worker-gpu", Uid: "uid-1"}},
	})
	if err != nil || resp.Claims["uid-1"] == nil || resp.Claims["uid-1"].Error != "" {
		t.Errorf("NodeUnprepareResources = %+v, %v, want an entry for uid-1 with no error", resp, err)
	}
}

// Keep the test name short. t.TempDir includes it in both Unix socket
// paths, which Linux limits to 107 bytes.
// The kubelet dials the registration socket and reads the driver's
// name and the plugin socket from GetInfo, then dials that socket.
func TestKubeletDialsTheRegisteredPlugin(t *testing.T) {
	dir := t.TempDir()
	savedRegistry, savedPlugin := draRegistryDir, draPluginDir
	draRegistryDir, draPluginDir = dir, filepath.Join(dir, DriverName)
	t.Cleanup(func() { draRegistryDir, draPluginDir = savedRegistry, savedPlugin })

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	ready := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		defer close(served)
		served <- serveDRA(ctx, ready)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("serveDRA returned %v after its context ended, want nil", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serveDRA did not return within 10 seconds of its context ending")
		}
	})
	select {
	case <-ready:
	case err := <-served:
		t.Fatalf("the DRA plugin stopped before registration: %v", err)
	case <-ctx.Done():
		t.Fatalf("waiting for the DRA plugin: %v", ctx.Err())
	}

	registration := dial(t, filepath.Join(dir, DriverName+"-reg.sock"))
	info, err := regv1.NewRegistrationClient(registration).GetInfo(ctx, &regv1.InfoRequest{})
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if info.Name != DriverName || info.Type != regv1.DRAPlugin {
		t.Errorf("info = %+v, want name %q and type %q", info, DriverName, regv1.DRAPlugin)
	}
	plugin := dial(t, info.Endpoint)
	resp, err := drav1.NewDRAPluginClient(plugin).NodePrepareResources(ctx, &drav1.NodePrepareResourcesRequest{
		Claims: []*drav1.Claim{{Uid: "uid-1"}},
	})
	if err != nil || resp.Claims["uid-1"] == nil {
		t.Errorf("NodePrepareResources over the socket = %+v, %v, want an entry for uid-1", resp, err)
	}

}

func dial(t *testing.T, socket string) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("creating the client for %s: %v", socket, err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestTheRegistrarAcceptsEitherRegistrationStatus(t *testing.T) {
	registrar := &draRegistrar{}
	for _, status := range []*regv1.RegistrationStatus{
		{PluginRegistered: true},
		{PluginRegistered: false, Error: "a plugin of this name is registered"},
	} {
		if _, err := registrar.NotifyRegistrationStatus(context.Background(), status); err != nil {
			t.Errorf("NotifyRegistrationStatus(%+v) returned %v, want nil", status, err)
		}
	}
}

func TestAPluginDirectoryThatCannotBeMadeFailsTheServe(t *testing.T) {
	saved := draPluginDir
	draPluginDir = "/dev/null/media.liken.sh"
	t.Cleanup(func() { draPluginDir = saved })
	if err := serveDRAPlugin(context.Background()); err == nil {
		t.Error("serveDRAPlugin returned no error for a plugin directory under /dev/null")
	}
}

func TestRegistrationNeedsAWritableRegistry(t *testing.T) {
	registry, plugin := draRegistryDir, draPluginDir
	t.Cleanup(func() { draRegistryDir, draPluginDir = registry, plugin })
	draPluginDir = t.TempDir()
	draRegistryDir = filepath.Join(draPluginDir, "missing")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := serveDRAPlugin(ctx); err == nil || !strings.Contains(err.Error(), "registration socket") {
		t.Fatalf("registration returned %v", err)
	}
}

func TestThePluginDoesNotRegisterWithoutAListeningSocket(t *testing.T) {
	registry, plugin := draRegistryDir, draPluginDir
	t.Cleanup(func() { draRegistryDir, draPluginDir = registry, plugin })
	draPluginDir = t.TempDir()
	draRegistryDir = draPluginDir
	// A nonempty directory at the endpoint cannot be replaced by
	// removing the stale socket file.
	if err := os.MkdirAll(filepath.Join(draPluginDir, "dra.sock", "occupied"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := serveDRAPlugin(ctx); err == nil || !strings.Contains(err.Error(), "plugin socket") {
		t.Fatalf("startup returned %v", err)
	}
	if _, err := os.Stat(filepath.Join(draRegistryDir, DriverName+"-reg.sock")); !os.IsNotExist(err) {
		t.Errorf("registration socket still exists, stat returned %v", err)
	}
}
