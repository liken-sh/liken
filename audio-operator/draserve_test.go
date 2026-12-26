package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
	regv1 "k8s.io/kubelet/pkg/apis/pluginregistration/v1"
)

// registeredPlugin starts the plugin in a temporary directory and
// returns after it answers on its registration socket, as the kubelet
// sees it.
func registeredPlugin(t *testing.T) (socket string, stop, wait func()) {
	t.Helper()
	dir := t.TempDir()
	savedRegistry, savedPlugin := draRegistryDir, draPluginDir
	draRegistryDir, draPluginDir = dir, filepath.Join(dir, "plugin")
	t.Cleanup(func() { draRegistryDir, draPluginDir = savedRegistry, savedPlugin })
	socket = filepath.Join(dir, DriverName+"-reg.sock")

	ctx, stop := context.WithCancel(t.Context())
	wait = startDRAPlugin(ctx, nil, nil, nil, newGraphFeed(), hookProgram{})
	t.Cleanup(func() { stop(); wait() })

	conn, err := grpc.NewClient("unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff:           backoff.Config{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond},
			MinConnectTimeout: 10 * time.Second,
		}))
	if err != nil {
		t.Fatalf("creating the client for %s: %v", socket, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := regv1.NewRegistrationClient(conn).GetInfo(deadline, &regv1.InfoRequest{}, grpc.WaitForReady(true)); err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	return socket, stop, wait
}

// The name is short because t.TempDir includes it in the paths of both
// sockets, which Linux limits to 107 bytes.
func TestStopDeletesTheSocket(t *testing.T) {
	socket, stop, wait := registeredPlugin(t)

	stop()
	wait()

	if _, err := os.Lstat(socket); !os.IsNotExist(err) {
		t.Errorf("stat of the registration socket returned %v after the plugin stopped, want it deleted", err)
	}
}
