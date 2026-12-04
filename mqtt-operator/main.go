// mqtt-operator runs a Mosquitto broker for each managed Broker, keeps a
// connection to each external Broker, and signs the certificates that
// client pods present to the brokers.
//
// The same binary runs in each broker's pod as the reloader:
// `mqtt-operator reload <directory>` signals Mosquitto when the kubelet
// writes a renewed certificate (reload.go).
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

// version is the release of the binary. The image build sets it.
var version = "dev"

// The Deployment sets these from the downward API. The election uses the
// pod name as the start of this process's holder identity in the Lease.
const (
	podNameVariable      = "POD_NAME"
	podNamespaceVariable = "POD_NAMESPACE"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version":
			fmt.Println("mqtt-operator", version)
			return
		case reloadCommand:
			os.Exit(runReload(os.Stderr, os.Args[2:]))
		}
	}
	if err := operate(); err != nil {
		fmt.Fprintf(os.Stderr, "mqtt-operator: %v\n", err)
		os.Exit(1)
	}
}

// operate builds the in-cluster clients and runs the operator's process
// (leader.go). On SIGTERM the process finishes the pass in progress and
// releases the Lease.
func operate() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	name, namespace := os.Getenv(podNameVariable), os.Getenv(podNamespaceVariable)
	if name == "" || namespace == "" {
		return fmt.Errorf("%s and %s must be set", podNameVariable, podNamespaceVariable)
	}
	s, err := readSettings(os.Getenv)
	if err != nil {
		return err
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
	var dialer net.Dialer
	return process{
		client:    client.WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease,
		dial:      dialer.DialContext,
		settings:  s,
		pod:       name,
		namespace: namespace,
		report:    func(line string) { fmt.Fprintf(os.Stderr, "mqtt-operator: %s\n", line) },
		log:       os.Stderr,
		exit:      os.Exit,
	}.operate(ctx)
}
