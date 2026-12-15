package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes/watch"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const (
	fluxSyncCondition = "FluxSyncReady"
	fluxSourceKind    = "GitRepository"
	fluxSyncKind      = "Kustomization"
	fluxSyncName      = "flux-system"
)

// The Role and both kinds arrive with the feature. A new operator can
// run before any of them exist. Keep these watches off the path to a
// reboot grant, even if the API server never answers their first list.
type fluxWatches struct {
	stop         context.CancelFunc
	active       bool
	source, sync *fluxWatch
}

type fluxWatch struct {
	kind     string
	cache    *informer.Collection
	answered atomic.Bool
	failure  atomic.Pointer[string]
}

func watchFlux(ctx context.Context, client dynamic.Interface, wake func(), restarted func(string), active bool) *fluxWatches {
	ctx, stop := context.WithCancel(ctx)
	start := func(kind, group, resource string) *fluxWatch {
		w := &fluxWatch{kind: kind}
		source := informer.Source{
			Resource:  schema.GroupVersionResource{Group: group, Version: "v1", Resource: resource},
			Namespace: fluxNamespace, FieldSelector: "metadata.name=" + fluxSyncName,
		}
		handler := watch.WakeOnEdit[annotatedObject](source, wake)
		if active {
			// The writer also needs the source artifact and the sync inventory.
			handler = watch.WakeOnChange[annotatedObject](source, wake)
		}
		w.cache = informer.Start(ctx, client, source, informer.Options{
			Handler:             handler,
			UnreadyOnWatchError: true,
			Synced: func() {
				w.failure.Store(nil)
				w.answered.Store(true)
				wake()
			},
			Recovered: wake,
			Reopened: func() {
				restarted(kind)
				if w.failure.Swap(nil) != nil {
					wake()
				}
			},
			ListFailed: func(err error) {
				message := "the API server could not list the object"
				switch {
				case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
					message = "the operator lacks permission to list the object"
				case apierrors.IsNotFound(err):
					message = "the API server does not serve this kind"
				}
				w.failure.Store(&message)
				wake()
			},
		})
		return w
	}
	return &fluxWatches{stop: stop, active: active,
		source: start(fluxSourceKind, "source.toolkit.fluxcd.io", "gitrepositories"),
		sync:   start(fluxSyncKind, "kustomize.toolkit.fluxcd.io", "kustomizations"),
	}
}

func (r *fleetReader) trackFlux(enabled, active bool) {
	if r.flux != nil && (!enabled || active != r.flux.active) {
		r.flux.stop()
		r.flux = nil
	}
	if enabled && r.flux == nil && r.startFlux != nil {
		r.flux = r.startFlux(active)
	}
}

type fluxObject[T any] struct {
	Metadata struct {
		DeletionTimestamp string `json:"deletionTimestamp"`
	} `json:"metadata"`
	Spec T `json:"spec"`
}

func fluxSpec[T any](r *fleetReader, w *fluxWatch) (T, *api.Condition) {
	var zero T
	failure := w.failure.Load()
	if failure == nil && !w.answered.Load() {
		return zero, &api.Condition{Type: fluxSyncCondition, Status: api.ConditionUnknown, Reason: "FluxSyncStarting",
			Message: "The cluster operator is waiting for the first read of the Flux sync objects"}
	}
	view := r.current(w.cache)
	obj, found, ok := watch.Get[fluxObject[T]](view, fluxNamespace+"/"+fluxSyncName)
	if failure != nil || !ok {
		detail := "the watch is not ready. Check the operator's list and watch permissions"
		if failure != nil {
			detail = *failure
		} else if view.Ready() {
			detail = "the operator could not decode its spec"
		}
		return zero, &api.Condition{Type: fluxSyncCondition, Status: api.ConditionUnknown, Reason: "FluxSyncUnavailable",
			Message: fmt.Sprintf("Cannot check the %s %s/%s because %s", w.kind, fluxNamespace, fluxSyncName, detail)}
	}
	if !found || obj.Metadata.DeletionTimestamp != "" {
		return zero, &api.Condition{Type: fluxSyncCondition, Status: api.ConditionFalse, Reason: "FluxSyncMissing",
			Message: fmt.Sprintf("The %s %s/%s is missing or being deleted", w.kind, fluxNamespace, fluxSyncName)}
	}
	return obj.Spec, nil
}

// This condition compares the fields that init renders. The Flux
// controllers report whether the repository synced successfully.
func (r *fleetReader) fluxSync(c *cluster.Cluster) *api.Condition {
	cfg, err := c.FluxConfig()
	if err != nil {
		return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionFalse, Reason: "FluxConfigInvalid", Message: err.Error()}
	}
	if cfg == nil || r.flux == nil {
		return nil
	}
	source, problem := fluxSpec[cluster.FluxSourceSpec](r, r.flux.source)
	if problem != nil {
		return problem
	}
	sync, problem := fluxSpec[cluster.FluxSyncSpec](r, r.flux.sync)
	if problem != nil {
		return problem
	}
	wantSource, wantSync := cfg.SyncObjects()
	var fields []string
	for _, name := range wantSource.Differences(source) {
		fields = append(fields, fluxSourceKind+".spec."+name)
	}
	for _, name := range wantSync.Differences(sync) {
		fields = append(fields, fluxSyncKind+".spec."+name)
	}
	if len(fields) > 0 {
		return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionFalse, Reason: "FluxSyncDiffers",
			Message: "The Flux sync objects differ from the Cluster in " + strings.Join(fields, ", ")}
	}
	return &api.Condition{Type: fluxSyncCondition, Status: api.ConditionTrue, Reason: "FluxSyncMatches",
		Message: "The Flux sync objects match the Cluster declaration"}
}
