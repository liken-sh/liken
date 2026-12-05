package main

// Only one copy of the operator may act at a time. Two copies would both
// sign a request, and the API server would refuse the second status
// write, or both would mint a CA when the Secret is missing. A rolling
// update, a network partition, or more than one replica can start a
// second copy, so the copies elect a leader through kubernetes/election.
//
// A copy that does not hold the Lease only waits for it. The client
// calls Lead.MayWrite before each write, so a leader that cannot renew
// the Lease stops writing before another copy can take it.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/events"
)

// leaseName is the Lease the copies compete for, in the operator's own
// namespace.
const leaseName = "mqtt-operator"

// component names the operator in the Events it posts.
const component = "mqtt-operator"

// process is one running copy of the operator.
type process struct {
	// client sends every request of the operator. main builds it with
	// WithWaitContext(stop), so each write either returns before operate
	// releases the Lease or is never sent.
	client *apiclient.Client
	// watcher opens the watches.
	watcher dynamic.Interface
	// lease is the configuration the election uses for the Lease.
	lease *rest.Config
	// dial opens the connections to external Brokers.
	dial     func(ctx context.Context, network, address string) (net.Conn, error)
	settings settings

	// pod and namespace are the name and namespace of the operator's own
	// pod. The CA's Secret and the Lease are in namespace.
	pod       string
	namespace string

	// report receives the election's log lines, and log the operator's.
	// exit ends the process when it loses the Lease.
	report func(line string)
	log    io.Writer
	exit   func(code int)
}

// operate waits for the Lease, then runs the operator until stop ends.
// It returns nil when stop ends before this copy gets the Lease.
//
// operate releases the Lease only after the operator has stopped and
// the Event recorder has shut down, so no write of this copy is in
// flight when another copy takes over. When Shutdown times out, operate
// returns the error and keeps the Lease, which then expires.
func (p process) operate(stop context.Context) error {
	lead, err := election.Start(stop, p.lease, election.Options{
		Name:      leaseName,
		Namespace: p.namespace,
		Pod:       p.pod,
		Report:    p.report,
		Exit:      p.exit,
	})
	if errors.Is(err, election.ErrStopped) {
		return nil
	}
	if err != nil {
		return err
	}
	client := p.client.WithWriteGuard(lead.MayWrite)
	s := p.settings
	recorder := events.New(context.Background(), client, component, events.Options{Instance: p.pod, Log: p.log})
	a := newAuthority(client, recorder, s, p.namespace)
	a.log = p.log
	o := &operator{client: client, recorder: recorder, settings: s, log: p.log,
		connector: newConnector(client, p.dial, nil)}
	o.run(stop, p.watcher, a)
	ctx, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	if err := recorder.Shutdown(ctx); err != nil {
		return fmt.Errorf("leaving the Lease to expire because the Event recorder did not shut down: %w", err)
	}
	lead.StepDown()
	return nil
}
