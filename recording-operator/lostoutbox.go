package main

// An outbox claim that somebody deleted, or a namespace that is going away
// with it. The audio in the claim is then gone, and no Job can run.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// outboxMissing reports whether the outbox claim doesn't exist. The
// operator reads it only when the scheduler refuses a Job's pod or before
// a discard, so it needs no watch of every claim in the cluster.
func (o *operator) outboxMissing(r *recording.Recording) (bool, error) {
	path := "/api/v1/namespaces/" + r.Metadata.Namespace + "/persistentvolumeclaims/" + r.Spec.Outbox.ClaimName
	err := o.client.RequestJSON(http.MethodGet, path, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the outbox claim %s: %w", r.Spec.Outbox.ClaimName, err)
	}
	return false, nil
}

func lostOutbox(r *recording.Recording) *waiting {
	return &waiting{reasonOutboxMissing, fmt.Sprintf(
		"The outbox claim %s doesn't exist, and it had the session's audio. If it is gone for good, set the annotation %s to true and delete the Recording",
		r.Spec.Outbox.ClaimName, annotationDiscardAudio)}
}

// outboxLost reports whether a discard has nothing to delete, because the
// claim doesn't exist. A claim that exists and can't be mounted can still
// have the audio, so its discard waits.
func (o *operator) outboxLost(r *recording.Recording) (bool, error) {
	running, err := o.jobs.get(r.Metadata.Namespace, childName(r, commandDiscard))
	if err != nil {
		return false, fmt.Errorf("reading the discard Job: %w", err)
	}
	if running != nil && !o.waitsForScheduler(running) {
		return false, nil
	}
	return o.outboxMissing(r)
}

func (o *operator) waitsForScheduler(j *job) bool {
	return slices.ContainsFunc(o.podsOf(j), func(p pod) bool { return unscheduled(&p) != "" })
}

// probeNamespace returns apiclient.ErrNamespaceTerminating when the
// namespace is being deleted. It asks for a ConfigMap with a dry run, which
// stores nothing. The API server refuses that as it would refuse a Job, and
// the operator needs no permission to read namespaces.
func (o *operator) probeNamespace(namespace string) error {
	body := []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"generateName":"` + componentName + `-"}}`)
	err := o.client.RequestJSON(http.MethodPost, configMapsPath(namespace)+"?dryRun=All", body, nil)
	if err != nil {
		return fmt.Errorf("asking whether the namespace is being deleted: %w", err)
	}
	return nil
}
