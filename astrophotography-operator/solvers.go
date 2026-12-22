package main

// The Solver loop. For each Solver, the operator creates its
// Deployment and Service, and writes the solver's endpoint, its catalog,
// and the Ready condition to the status. solvercatalog.go asks each ready
// pod for its catalog, and solverready.go says why a Solver isn't Ready.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const solversPath = "/apis/" + astrophotography.Group + "/" + astrophotography.Version + "/solvers"

func solverPath(namespace, name string) string {
	return "/apis/" + astrophotography.Group + "/" + astrophotography.Version + "/namespaces/" + namespace + "/solvers/" + name
}

// solverLoop holds the memo of status writes and the catalog of each
// solver pod, keyed by the pod's UID. Both are caches, and a new leader
// fills them again from the API server and the pods.
type solverLoop struct {
	versions *memo.Versions
	mu       sync.Mutex
	reads    map[string]*catalogRead
	// running counts the goroutines that read a pod's catalog, so the
	// operator can wait for them to stop before it releases the Lease.
	running sync.WaitGroup
}

func newSolverLoop() *solverLoop {
	return &solverLoop{versions: memo.New(), reads: map[string]*catalogRead{}}
}

// solverPass reconciles every Solver once, and stops reading the catalog
// of each pod that no Solver reports.
func (o *operator) solverPass(ctx context.Context, loop *solverLoop) error {
	store := informer.Held{View: o.stores.collections[astrophotography.SolverKind.Name].View(), Versions: loop.versions}
	solvers, err := informer.List[astrophotography.Solver](o.client, store, solversPath, memo.NamespacedPath(solverPath))
	if err != nil {
		return err
	}
	var errs []error
	pods := map[string]bool{}
	for i := range solvers {
		s := &solvers[i]
		if s.Metadata.DeletionTimestamp != nil {
			continue
		}
		uid, err := o.reconcileSolver(ctx, loop, s)
		pods[uid] = true
		if err != nil {
			errs = append(errs, fmt.Errorf("reconciling Solver %s/%s: %w", s.Metadata.Namespace, s.Metadata.Name, err))
		}
	}
	loop.forget(pods)
	return errors.Join(errs...)
}

// reconcileSolver creates the Solver's workload and writes its status.
// It returns the UID of the pod that the status reports, so that
// solverPass keeps what it read from that pod.
func (o *operator) reconcileSolver(ctx context.Context, loop *solverLoop, s *astrophotography.Solver) (string, error) {
	name := solverName(s.Metadata.Name)
	var failed error
	switch {
	case s.Spec.Catalog.Image == "":
		// The pod of such a Solver could only be one of an older operator,
		// which has no use without the operator that it belongs to.
		failed = o.remove(s.Metadata.Namespace, name)
	case o.images == (podImages{}):
		failed = errNoImages
	default:
		failed = o.ensure(solverWorkload(s, o.images))
	}
	p := reportedPod(o.podsOf(s.Metadata.Namespace, astrophotography.Group+"/"+roleSolver, s.Metadata.Name))
	report := solverReport{image: s.Spec.Catalog.Image, pod: p, endpoint: solverEndpoint(s.Metadata.Namespace, name)}
	switch {
	case failed != nil:
		report.failure = failed
	case s.Spec.Catalog.Image != "" && p != nil && p.ready():
		report.catalog, report.failure = loop.catalog(ctx, o, p)
	}
	uid := ""
	if p != nil {
		uid = p.Metadata.UID
	}
	return uid, errors.Join(failed, o.writeSolverStatus(s, loop, report))
}

// writeSolverStatus writes the status when it differs from the stored
// one, and posts an Event when the write changed Ready.
func (o *operator) writeSolverStatus(s *astrophotography.Solver, loop *solverLoop, r solverReport) error {
	next, bad := r.ready()
	transitioned := false
	apply := func(copied *astrophotography.Solver) bool {
		before := copied.Status
		before.Conditions = slices.Clone(before.Conditions)
		status := &copied.Status
		status.ObservedGeneration = copied.Metadata.Generation
		status.Endpoint, status.Catalog = nil, nil
		if r.catalog != nil {
			endpoint := r.endpoint
			status.Endpoint, status.Catalog = &endpoint, r.catalog
		}
		next.ObservedGeneration = copied.Metadata.Generation
		transitioned = conditions.Set(&status.Conditions, next)
		return !reflect.DeepEqual(before, copied.Status)
	}
	wrote, err := informer.SettleStatus(o.client, loop.versions, solverPath(s.Metadata.Namespace, s.Metadata.Name), s, apply)
	if wrote && transitioned {
		o.recorder.Transition(events.ObjectReference{
			APIVersion: astrophotography.APIVersion, Kind: astrophotography.SolverKind.Name,
			Namespace: s.Metadata.Namespace, Name: s.Metadata.Name, UID: s.Metadata.UID,
		}, next, bad)
	}
	return err
}
