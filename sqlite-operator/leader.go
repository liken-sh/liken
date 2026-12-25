package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

const component = "sqlite-operator"

type process struct {
	client         *apiclient.Client
	watcher        dynamic.Interface
	lease          *rest.Config
	pod, namespace string
	check          schemaCheck
	signing        podcertificates.Settings
	metrics        *operatorMetrics
}

func (p process) operate(stop context.Context) error {
	lead, err := election.Start(stop, p.lease, election.Options{Name: component, Namespace: p.namespace, Pod: p.pod})
	if errors.Is(err, election.ErrStopped) {
		return nil
	}
	if err != nil {
		return err
	}
	client := p.client.WithWaitContext(stop).WithWriteGuard(lead.MayWrite)
	image, err := p.keeperImage(client)
	if err != nil {
		lead.StepDown()
		return err
	}
	recorder := events.New(context.Background(), client, component, events.Options{Instance: p.pod})
	o := operator{client: client, recorder: recorder, check: p.check, image: image, namespace: p.namespace, signing: p.signing, metrics: p.metrics}
	stopped := o.run(stop, p.watcher)

	// Never release a Lease while a signer or recorder can still write.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, done := range stopped {
		select {
		case <-done:
		case <-ctx.Done():
			return fmt.Errorf("leaving the Lease to expire while stopping the operator: %w", ctx.Err())
		}
	}
	shutdown, finish := context.WithTimeout(ctx, events.ShutdownTimeout)
	defer finish()
	if err := recorder.Shutdown(shutdown); err != nil {
		return fmt.Errorf("leaving the Lease to expire while posting Events: %w", err)
	}
	lead.StepDown()
	return nil
}

func (p process) keeperImage(client *apiclient.Client) (string, error) {
	pod, err := apiclient.Get[core.Pod](client, "/api/v1/namespaces/"+p.namespace+"/pods/"+p.pod)
	if err != nil {
		return "", fmt.Errorf("reading the operator pod %s/%s: %w", p.namespace, p.pod, err)
	}
	for _, c := range pod.Spec.Containers {
		if c.Name == "operator" && c.Image != "" {
			return c.Image, nil
		}
	}
	return "", fmt.Errorf("pod %s/%s has no operator container with an image", p.namespace, p.pod)
}
