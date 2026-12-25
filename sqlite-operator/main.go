package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := command(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sqlite-operator:", err)
		os.Exit(1)
	}
}

func command(ctx context.Context, args []string) error {
	switch strings.Join(args, " ") {
	case "operator":
		return operate(ctx)
	case "agent":
		return agentCommand(ctx)
	case "plugin":
		node, err := variable("NODE_NAME")
		if err != nil {
			return err
		}
		return runPlugin(ctx, node)
	case "keeper":
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", keeperPort))
		if err != nil {
			return err
		}
		return keep(ctx, listener)
	case "read":
		return readCopy(ctx)
	}
	return errors.New("usage: sqlite-operator operator | agent | plugin | keeper | read")
}

func variable(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("set %s from the fields of the pod", name)
	}
	return value, nil
}

func operate(ctx context.Context) error {
	name, e1 := variable("POD_NAME")
	ns, e2 := variable("POD_NAMESPACE")
	signing, e3 := signerSettings(os.Getenv)
	if err := errors.Join(e1, e2, e3); err != nil {
		return err
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: election.RequestTimeout})
	if err != nil {
		return err
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return err
	}
	lease, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	check := func(accepted, proposed string) error { return checkSchema(ctx, accepted, proposed) }
	listener, err := listenForMetrics(os.Getenv(metricsAddress))
	if err != nil {
		return err
	}
	metrics := newOperatorMetrics()
	if listener != nil {
		// A process that waits for the Lease serves them too.
		go func() {
			if err := serveMetrics(ctx, listener, metrics.registry); err != nil {
				slog.Error("Serving the metrics failed", "error", err)
			}
		}()
	}
	return process{client: client, watcher: watcher, lease: lease, pod: name, namespace: ns, check: check, signing: signing, metrics: metrics}.operate(ctx)
}

// checkSchema asks SQLite, as each agent does again before it applies one.
func checkSchema(ctx context.Context, accepted, proposed string) error {
	next, err := store.ReadSchema(ctx, proposed)
	if err != nil {
		return err
	}
	var old *store.Schema
	if accepted != "" {
		if old, err = store.ReadSchema(ctx, accepted); err != nil {
			return fmt.Errorf("reading the accepted schema: %w", err)
		}
	}
	_, err = store.Compare(ctx, old, next)
	return err
}

func agentCommand(ctx context.Context) error {
	node, e1 := variable("NODE_NAME")
	ns, e2 := variable("POD_NAMESPACE")
	pod, e3 := variable("POD_NAME")
	if err := errors.Join(e1, e2, e3); err != nil {
		return err
	}
	if err := checkDisk(stateDir); err != nil {
		return err
	}
	boot, err := store.BootID()
	if err != nil {
		return err
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: 30 * time.Second})
	if err != nil {
		return err
	}
	watcher, err := informer.InCluster()
	if err != nil {
		return err
	}
	metrics, err := listenForMetrics(os.Getenv(metricsAddress))
	if err != nil {
		return err
	}
	probes, err := net.Listen("tcp", agentAddress)
	if err != nil {
		return err
	}
	return runAgent(ctx, agentConfig{
		Node: node, Namespace: ns, Pod: pod, StateDir: stateDir, RunDir: runDir, TLSDir: tlsDir,
		BootID: boot, Client: client, Watcher: watcher, Reserve: defaultReserve, Metrics: metrics, Probes: probes,
	})
}
