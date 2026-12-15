package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/watch"
)

type fluxWriter struct {
	id, stamp string
	source    cluster.FluxSourceSpec
	target    cluster.FluxSyncSpec
}

// Each pass makes at most one change. The next pass reads the result
// before taking another step. A successor can continue from the same
// objects without knowing how far its predecessor got.
func (r *fleetReader) writeFluxSync(doc *cluster.Cluster, term fluxTerm) *api.Condition {
	request, state := doc.Spec.FluxSyncTransfer, doc.Status.FluxSyncTransfer
	if !fluxActive(doc) || request.Validate() != nil || term.PodUID == "" || term.Holder == "" || term.LeaseUID == "" {
		return fluxBlocked("Cannot confirm the active Flux transfer and election term")
	}
	cfg, err := doc.FluxConfig()
	if err != nil || cfg == nil {
		return fluxBlocked("The elected writer needs a valid Flux declaration")
	}
	writer := fluxWriter{id: request.ID, stamp: term.stamp(doc)}
	writer.source, writer.target = cfg.SyncObjects()
	adopting := state.AdoptedID == ""

	// The cache can save a round trip while nothing needs writing.
	// Adoption, mutations and their preconditions always use fresh reads.
	if !adopting && r.flux != nil && r.flux.active {
		source, _, sourceOK := watch.Get[fluxSource](r.current(r.flux.source.cache), fluxNamespace+"/"+fluxSyncName)
		target, _, targetOK := watch.Get[fluxTarget](r.current(r.flux.sync.cache), fluxNamespace+"/"+fluxSyncName)
		if !sourceOK || !targetOK || r.flux.source.failure.Load() != nil || r.flux.sync.failure.Load() != nil {
			return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionUnknown, Reason: "FluxSyncUnavailable",
				Message: "Waiting for the Flux watches before checking the elected writer"}
		}
		pair := fluxPair{source: source, target: target}
		if pair.check(doc, false) == nil {
			if action, result := writer.next(pair); action == nil {
				return result
			}
		}
	}

	pair, err := readFluxPair(r.client)
	if err != nil {
		return fluxBlocked(err.Error())
	}
	if err := pair.check(doc, adopting); err != nil {
		return fluxBlocked(err.Error())
	}
	action, result := writer.next(pair)
	if err := term.confirm(r.client, doc); err != nil {
		return fluxBlocked(err.Error())
	}
	if action == nil {
		return result
	}
	if err := writer.apply(r, doc, action); err != nil {
		return fluxBlocked(err.Error())
	}
	return fluxPending("Waiting to verify the " + action.kind + " after the operator's write")
}

func fluxBlocked(message string) *api.Condition {
	return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionFalse, Reason: "FluxSyncBlocked", Message: message}
}

func fluxPending(message string) *api.Condition {
	return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionUnknown, Reason: "FluxSyncPending", Message: message}
}

type fluxAction struct {
	kind     string
	existing *fluxMetadata
	spec     any
	event    string
	message  string
}

func (w fluxWriter) stamped(m fluxMetadata) bool {
	return m.Annotations[fluxTransferMark] == w.id && m.Annotations[fluxTermMark] == w.stamp
}

func (w fluxWriter) next(p fluxPair) (*fluxAction, *api.Condition) {
	source, target := p.source, p.target
	if source != nil && !w.stamped(source.Metadata) {
		return &fluxAction{fluxSourceKind, &source.Metadata, nil, "FluxSyncStamped", "Stamped the GitRepository with the current election term and Cluster generation"}, nil
	}
	if target != nil && !w.stamped(target.Metadata) {
		return &fluxAction{fluxSyncKind, &target.Metadata, nil, "FluxSyncStamped", "Stamped the Kustomization with the current election term and Cluster generation"}, nil
	}
	// Changing the source first could reconcile the old path against
	// an unrelated tree. Never claim a user's existing suspension.
	changing := source == nil || len(w.source.Differences(source.Spec)) > 0
	resume := target != nil && target.Metadata.Annotations[fluxSuspensionMark] == w.id
	if target != nil && !target.Spec.Suspend && (changing || resume && !source.ready()) {
		return &fluxAction{fluxSyncKind, &target.Metadata, map[string]bool{"suspend": true}, "FluxSyncSuspended", "Suspended the Kustomization while its source changes"}, nil
	}
	if changing {
		if source == nil {
			return &fluxAction{fluxSourceKind, nil, w.source, "FluxSyncCreated", "Created the GitRepository"}, nil
		}
		// GitRepository references take precedence over branch. Deleting
		// only the competing selectors preserves unrelated source fields.
		spec := map[string]any{
			"url": w.source.URL, "interval": w.source.Interval, "secretRef": w.source.SecretRef,
			"ref": map[string]any{"branch": w.source.Ref.Branch, "tag": nil, "semver": nil, "commit": nil, "name": nil},
		}
		return &fluxAction{fluxSourceKind, &source.Metadata, spec, "FluxSyncUpdated", "Updated the GitRepository"}, nil
	}

	if target == nil || resume || len(w.target.Differences(target.Spec.FluxSyncSpec)) > 0 {
		if !source.ready() {
			return nil, fluxPending("Waiting for a ready artifact for the current GitRepository generation")
		}
		spec := map[string]any{
			"interval": w.target.Interval, "path": w.target.Path, "prune": w.target.Prune,
			"sourceRef": w.target.SourceRef,
		}
		if target == nil {
			// A create can arrive after a leadership change. Only a
			// subsequent versioned patch can start this sync.
			spec["suspend"] = true
			return &fluxAction{fluxSyncKind, nil, spec, "FluxSyncCreated", "Created the Kustomization suspended"}, nil
		}
		if target.Spec.SourceRef.Namespace != "" && target.Spec.SourceRef.Namespace != fluxNamespace {
			spec["sourceRef"] = map[string]any{"kind": w.target.SourceRef.Kind, "name": w.target.SourceRef.Name, "namespace": nil}
		}
		if resume {
			spec["suspend"] = false
			return &fluxAction{fluxSyncKind, &target.Metadata, spec, "FluxSyncResumed", "Updated and resumed the Kustomization"}, nil
		}
		return &fluxAction{fluxSyncKind, &target.Metadata, spec, "FluxSyncUpdated", "Updated the Kustomization"}, nil
	}
	return nil, &api.Condition{Type: fluxSyncCondition, Status: api.ConditionTrue, Reason: "FluxSyncMatches",
		Message: "The Flux sync objects match the Cluster declaration and current election term"}
}

func (s *fluxSource) ready() bool {
	ready := api.FindCondition(s.Status.Conditions, "Ready")
	return s.Metadata.Generation > 0 && s.Status.ObservedGeneration == s.Metadata.Generation &&
		s.Status.Artifact.Revision != "" && ready != nil && ready.Status == api.ConditionTrue && ready.ObservedGeneration == s.Metadata.Generation
}

func (w fluxWriter) apply(r *fleetReader, doc *cluster.Cluster, a *fluxAction) error {
	collection, version := fluxSourceCollection, "source.toolkit.fluxcd.io/v1"
	if a.kind == fluxSyncKind {
		collection, version = fluxTargetCollection, "kustomize.toolkit.fluxcd.io/v1"
	}
	annotations := map[string]any{fluxTransferMark: w.id, fluxTermMark: w.stamp}
	if a.kind == fluxSyncKind && (a.existing == nil || a.event == "FluxSyncSuspended") {
		annotations[fluxSuspensionMark] = w.id
	}
	if a.event == "FluxSyncResumed" {
		annotations[fluxSuspensionMark] = nil
	}
	meta := map[string]any{"annotations": annotations}
	body := map[string]any{"metadata": meta}
	if a.spec != nil {
		body["spec"] = a.spec
	}

	if a.existing == nil {
		meta["name"], meta["namespace"] = fluxSyncName, fluxNamespace
		body["apiVersion"], body["kind"] = version, a.kind
	} else {
		// A later stamp also advances resourceVersion. Matching this
		// exact version guards both the term and all fields we read.
		meta["uid"], meta["resourceVersion"] = a.existing.UID, a.existing.ResourceVersion
	}
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("cannot encode the %s declaration", a.kind)
	}
	if a.existing == nil {
		err = r.client.RequestJSON(http.MethodPost, collection, data, nil)
	} else {
		err = kubernetes.PatchJSON(r.client, collection+"/"+fluxSyncName, data)
	}
	if errors.Is(err, apiclient.ErrForbidden) {
		return fmt.Errorf("the operator lacks permission to write the %s in flux-system", a.kind)
	}
	if errors.Is(err, apiclient.ErrConflict) {
		return fmt.Errorf("the %s changed during the pass. The operator will read it again", a.kind)
	}
	if err != nil {
		return fmt.Errorf("the API server did not confirm the write to the %s", a.kind)
	}
	r.recorder.Normal(clusterReference(doc), a.event, a.message)
	return nil
}
