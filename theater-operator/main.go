package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"k8s.io/client-go/rest"
)

var version = "dev"

const leaseName = "theater-operator"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := operate(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "theater-operator:", err)
		os.Exit(1)
	}
}

func operate(ctx context.Context) error {
	config, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: election.RequestTimeout})
	if err != nil {
		return err
	}
	return run(ctx, client, config, os.Getenv("POD_NAMESPACE"), os.Getenv("POD_NAME"))
}

func run(ctx context.Context, client *apiclient.Client, config *rest.Config, namespace, pod string) error {
	watches, err := informer.ForConfig(config)
	if err != nil {
		return err
	}
	lead, err := election.Start(ctx, config, election.Options{Name: leaseName, Namespace: namespace, Pod: pod, Report: func(msg string) { slog.Info(msg, "version", version) }})
	if errors.Is(err, election.ErrStopped) {
		return nil
	}
	if err != nil {
		return err
	}
	client = client.WithWriteGuard(lead.MayWrite)
	recorder := events.New(context.Background(), client, leaseName, events.Options{})
	o := operator{client: client.WithWaitContext(ctx), events: recorder, lease: leaseRef{leaseName, namespace, lead.Identity()}, wake: make(chan struct{}, 1)}
	o.control(ctx, watches)
	drain, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	if err := recorder.Shutdown(drain); err != nil {
		return err
	}
	lead.StepDown()
	return nil
}
