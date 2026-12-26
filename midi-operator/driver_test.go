package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
	regv1 "k8s.io/kubelet/pkg/apis/pluginregistration/v1"
)

func dial(t *testing.T, socket string) *grpc.ClientConn {
	t.Helper()
	connection, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	must(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// The kubelet finds the driver's endpoint through the registration
// socket, and calls it there. The sockets of the last pod are still in
// the way.
func TestTheKubeletReachesTheDriver(t *testing.T) {
	// A socket's path has at most 107 characters, and t.TempDir can be
	// longer.
	directory, err := os.MkdirTemp("", "midi")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	plugin, registry := filepath.Join(directory, "plugin"), filepath.Join(directory, "registry")
	must(t, os.MkdirAll(plugin, 0o755))
	must(t, os.MkdirAll(registry, 0o755))
	registration := filepath.Join(registry, "midi.liken.sh-reg.sock")
	must(t, os.WriteFile(registration, nil, 0o600))
	must(t, os.WriteFile(filepath.Join(plugin, "dra.sock"), nil, 0o600))

	router := newFakeRouter(t)
	n, err := newNode(nil, router, stage, router.sysfs, router.cdi(), func(line string) { t.Log(line) })
	must(t, err)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- serveDriver(ctx, n, plugin, registry) }()

	info, err := regv1.NewRegistrationClient(dial(t, registration)).GetInfo(t.Context(), &regv1.InfoRequest{}, grpc.WaitForReady(true))
	must(t, err)
	if info.Type != regv1.DRAPlugin || info.Name != "midi.liken.sh" || len(info.SupportedVersions) != 1 || info.SupportedVersions[0] != "v1.DRAPlugin" {
		t.Errorf("the registration is %+v, want the DRA driver midi.liken.sh with v1.DRAPlugin", info)
	}
	answer, err := drav1.NewDRAPluginClient(dial(t, info.Endpoint)).NodeUnprepareResources(t.Context(),
		&drav1.NodeUnprepareResourcesRequest{Claims: []*drav1.Claim{{Uid: "one", Name: "gone", Namespace: "studio"}}})
	must(t, err)
	if got := answer.Claims["one"]; got == nil || got.Error != "" {
		t.Errorf("the answer is %+v, want success for a claim that has nothing", got)
	}
	stop()
	if err := <-ended; err != nil {
		t.Errorf("the driver ended with %v", err)
	}
}
