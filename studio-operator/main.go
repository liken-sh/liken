// studio-operator keeps the wiring of a recording studio: which channel
// of which audio interface each instrument is plugged into. It finds
// the interface behind each entry of a Studio and the MIDI ports of its
// instruments, and reads the settings of the inputs and the USB routing of
// each Mixer over the network. It mutes an input when a client asks for it,
// and changes no other setting of a mixer.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// The Deployment sets these from the downward API. The election creates
// the Lease in the pod's namespace, and uses the pod name as the start of
// this process's holder identity in it.
const (
	podNameVariable      = "POD_NAME"
	podNamespaceVariable = "POD_NAMESPACE"
)

func main() {
	if err := operate(); err != nil {
		fmt.Fprintf(os.Stderr, "studio-operator: %v\n", err)
		os.Exit(1)
	}
}

// operate builds the in-cluster clients and runs the operator's
// process (leader.go). On SIGTERM the process finishes the object in
// progress, closes its connections, and releases the Lease.
func operate() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	name, namespace := os.Getenv(podNameVariable), os.Getenv(podNamespaceVariable)
	if name == "" || namespace == "" {
		return fmt.Errorf("%s and %s must be set", podNameVariable, podNamespaceVariable)
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: election.RequestTimeout})
	if err != nil {
		return fmt.Errorf("building the API client: %w", err)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return fmt.Errorf("building the watch client: %w", err)
	}
	lease, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("reading the in-cluster configuration for the Lease: %w", err)
	}
	readings := newMetrics(version)
	if address := os.Getenv(metricsAddressVariable); address != "" {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return fmt.Errorf("listening for scrapes of the metrics: %w", err)
		}
		go readings.serve(ctx, listener)
	}
	return process{
		client:    client.WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease,
		dial:      (&net.Dialer{}).DialContext,
		metrics:   readings,
		pod:       name,
		namespace: namespace,
		report:    func(line string) { fmt.Fprintf(os.Stderr, "studio-operator: %s\n", line) },
		exit:      os.Exit,
	}.operate(ctx)
}
