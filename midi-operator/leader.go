package main

// Only one matcher may act at a time. During a rollout two copies run,
// and each could keep a different port for the same MidiConnection. The
// copies elect a leader through kubernetes/election, and a copy that
// doesn't hold the Lease only waits for it. The client calls
// Lead.MayWrite before each write, so a leader that can't renew the
// Lease stops writing before another copy can take it.

import (
	"context"
	"errors"
	"fmt"
	"io"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/events"
)

// component is the source of each Event, and the name of the Lease in
// the operator's own namespace.
const component = "midi-operator"

// process is one running copy of the matcher.
type process struct {
	// client sends every write. main builds it with WithWaitContext(stop),
	// so when stop ends, a wait to retry after a 429 ends, and a request
	// already sent runs to its end.
	client  *apiclient.Client
	watcher dynamic.Interface
	// lease is the configuration that the election uses for the Lease.
	lease *rest.Config

	// The election writes the pod's name, with a random suffix, as this
	// copy's identity in the Lease, and creates the Lease in namespace.
	pod       string
	namespace string

	// report gets the log lines, and eventLog the Event recorder's. exit
	// ends the process when it loses the Lease. Tests replace all three.
	report   func(line string)
	eventLog io.Writer
	exit     func(code int)
}

// operate waits for the Lease, then matches until stop ends. It returns
// nil when stop ends before this copy gets the Lease.
//
// It releases the Lease only after the last pass has returned and the
// recorder has sent its last Event, so no write of this copy is in
// flight when another copy takes over. When the recorder doesn't finish
// in time, operate keeps the Lease, and another copy takes it when it
// expires.
func (p process) operate(stop context.Context) error {
	lead, err := election.Start(stop, p.lease, election.Options{
		Name:      component,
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
	recorder := events.New(context.Background(), client, component, events.Options{Instance: p.pod, Log: p.eventLog})
	newMatcher(client, recorder, p.pod, p.namespace, p.report).run(stop, p.watcher)
	ctx, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
	defer cancel()
	if err := recorder.Shutdown(ctx); err != nil {
		return fmt.Errorf("leaving the Lease to expire because the Event recorder did not shut down: %w", err)
	}
	lead.StepDown()
	return nil
}
