package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// A rejected request can echo the object's contents in the response
// body. Use the method, path and HTTP status for the Cluster and Event.
type fluxRemovalRequest apiclient.Outcome

func (r fluxRemovalRequest) failed(reason string) *api.Condition {
	cause := "no response from the API server"
	switch {
	case r.Status >= 400:
		cause = fmt.Sprintf("HTTP %d %s", r.Status, http.StatusText(r.Status))
	case r.Status != 0:
		cause = "cannot decode the API response"
	}
	return blockedFluxRemoval(reason, fmt.Sprintf("%s %s returned %s", r.Method, r.Path, cause))
}

// fluxFinalizersPending is the reason while Kubernetes deletes an object that
// has the finalizer of another controller.
const fluxFinalizersPending = "FluxFinalizersPending"

func blockedFluxRemoval(reason, message string) *api.Condition {
	return &api.Condition{
		Type: fluxTeardownCondition, Status: api.ConditionFalse, Reason: reason,
		Message: "Flux teardown will retry. " + message,
	}
}

// The watch can still show a retraction after a person has enabled
// Flux again. Read the Cluster after the target and before each write.
func (last *fluxRemovalRequest) checkRetraction(c *apiclient.Client, expected *cluster.Cluster) *api.Condition {
	live, err := kubernetes.GetCluster(c, expected.Metadata.Name)
	if err != nil {
		return last.failed("FluxClusterReadFailed")
	}
	if live.Metadata.Name != expected.Metadata.Name || live.Metadata.UID == "" || live.Metadata.UID != expected.Metadata.UID ||
		live.Metadata.Generation == 0 || live.Metadata.Generation != expected.Metadata.Generation ||
		live.FeatureEnabled(cluster.FeatureFlux) || !fluxTeardownAllowed(live) {
		return blockedFluxRemoval("FluxTeardownStale", "The current Cluster does not confirm this Flux retraction")
	}
	return nil
}

func (last *fluxRemovalRequest) deleteObserved(c *apiclient.Client, doc *cluster.Cluster, path string, meta api.ObjectMeta, reason string) *api.Condition {
	if meta.UID == "" || meta.ResourceVersion == "" {
		return blockedFluxRemoval(reason, "Missing metadata.uid or metadata.resourceVersion on "+path)
	}
	if blocked := last.checkRetraction(c, doc); blocked != nil {
		return blocked
	}
	opts, _ := json.Marshal(map[string]any{"preconditions": map[string]string{"uid": meta.UID, "resourceVersion": meta.ResourceVersion}})
	err := c.RequestJSON(http.MethodDelete, path, opts, nil)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return last.failed(reason)
	}
	return nil
}

type syncIdentity struct {
	Metadata struct {
		UID             string   `json:"uid"`
		ResourceVersion string   `json:"resourceVersion"`
		Finalizers      []string `json:"finalizers"`
	} `json:"metadata"`
}

// The controllers have stopped, so only liken can release their
// finalizer. Leave other controllers' finalizers in place. A patch
// against a different version could erase a concurrent addition.
func (last *fluxRemovalRequest) removeSyncObject(c *apiclient.Client, doc *cluster.Cluster, path string) *api.Condition {
	obj, err := apiclient.Get[syncIdentity](c, path)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err != nil {
		return last.failed("FluxObjectReadFailed")
	}
	meta := &obj.Metadata
	if meta.ResourceVersion == "" || meta.UID == "" {
		return blockedFluxRemoval("FluxObjectReadFailed", "Missing metadata.uid or metadata.resourceVersion on "+path)
	}
	const finalizer = "finalizers.fluxcd.io"
	if slices.Contains(meta.Finalizers, finalizer) {
		meta.Finalizers = slices.DeleteFunc(meta.Finalizers, func(name string) bool { return name == finalizer })
		patch, _ := json.Marshal(obj)
		if blocked := last.checkRetraction(c, doc); blocked != nil {
			return blocked
		}
		var patched syncIdentity
		err := c.Request(http.MethodPatch, path, "application/merge-patch+json", patch, &patched)
		if errors.Is(err, apiclient.ErrNotFound) {
			return nil
		}
		if err != nil {
			return last.failed("FluxFinalizerPatchFailed")
		}
		if patched.Metadata.UID != meta.UID || patched.Metadata.ResourceVersion == "" || slices.Contains(patched.Metadata.Finalizers, finalizer) {
			return blockedFluxRemoval("FluxFinalizerPatchFailed", "Cannot confirm removal of the Flux finalizer from "+path)
		}
		meta = &patched.Metadata
	}

	// Another controller can restore the Flux finalizer after our patch.
	// Only delete the UID and version from the API server's response.
	if blocked := last.deleteObserved(c, doc, path, api.ObjectMeta{UID: meta.UID, ResourceVersion: meta.ResourceVersion}, "FluxObjectDeleteFailed"); blocked != nil {
		return blocked
	}
	// A different finalizer may need the deletion timestamp before
	// its owner will release it. Keep the CRD until the object is gone.
	err = c.RequestJSON(http.MethodGet, path, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err != nil {
		return last.failed("FluxObjectReadFailed")
	}
	return blockedFluxRemoval(fluxFinalizersPending, "Waiting for deletion of "+path)
}
