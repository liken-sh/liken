// midi-operator connects the MIDI instruments that are plugged into the
// machines of a cluster. The kernel's MIDI router, the ALSA sequencer,
// carries the notes, and no note passes through this program.
//
// The program has two parts. With no argument it's the matcher, which
// runs once in the cluster and finds the ports that each MidiConnection
// selects (matcher.go). With the argument node, it runs on each machine
// that has the router, publishes the machine's MidiPorts, and makes the
// connections (node.go). It's also the DRA driver that gives a port to a
// pod (driver.go).
//
// The matcher runs the same image in other pods. send-clock sends the
// beat of a MidiClock (send.go), and read-patterns reads what the image of
// a Sequencer can play (patterns.go). watch-list is a container beside a
// program that plays somebody's files (files.go).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// The manifests in deploy/ set these from the downward API. The matcher
// needs the pod's name and namespace for its Lease, and the pod on a
// machine needs the name of its Node.
const (
	podNameVariable      = "POD_NAME"
	podNamespaceVariable = "POD_NAMESPACE"
	nodeNameVariable     = "NODE_NAME"
)

const nodeCommand = "node"

const (
	routerPath = "/dev/snd/seq"
	sysfsPath  = "/sys"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	var err error
	switch arguments := os.Args[1:]; {
	case len(arguments) == 0:
		err = runMatcher(ctx)
	case arguments[0] == nodeCommand && len(arguments) == 1:
		err = runNode(ctx)
	case arguments[0] == sendCommand:
		err = runSender(ctx, arguments[1:], os.Getenv(clockVariable))
	case arguments[0] == patternsCommand && len(arguments) == 1:
		err = readPatterns(patternsFile, corev1.TerminationMessagePathDefault, report)
	case arguments[0] == listCommand && len(arguments) == 1:
		err = watchList(ctx, listPath, corev1.TerminationMessagePathDefault, report)
	default:
		err = fmt.Errorf("the arguments are %q, and the first is none, %q, %q, %q, or %q", arguments, nodeCommand, sendCommand, patternsCommand, listCommand)
	}
	if err != nil {
		report(err.Error())
		os.Exit(1)
	}
}

func report(line string) { fmt.Fprintf(os.Stderr, "midi-operator: %s\n", line) }

func runMatcher(ctx context.Context) error {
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
	return process{
		client:    client.WithWaitContext(ctx),
		watcher:   watcher,
		lease:     lease,
		pod:       name,
		namespace: namespace,
		report:    report,
		exit:      os.Exit,
	}.operate(ctx)
}

func runNode(ctx context.Context) error {
	machine := os.Getenv(nodeNameVariable)
	if machine == "" {
		return fmt.Errorf("%s must be set", nodeNameVariable)
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: nodeRequestTimeout})
	if err != nil {
		return fmt.Errorf("building the API client: %w", err)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return fmt.Errorf("building the watch client: %w", err)
	}
	router, err := sequencer.Open(routerPath)
	if err != nil {
		return err
	}
	// Closing the router leaves every connection in place, so the music
	// goes on while the next pod starts.
	defer func() { _ = router.Close() }()
	n, err := newNode(client.WithWaitContext(ctx), router, machine, sysfsPath, cdiPath, report)
	if err != nil {
		return err
	}
	// When one of the two ends, the program ends, and the DaemonSet starts
	// it again.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	served := make(chan error, 1)
	go func() {
		defer stop()
		served <- serveDriver(ctx, n, pluginPath, registryPath)
	}()
	err = n.run(ctx, watcher)
	stop()
	return errors.Join(err, <-served)
}
