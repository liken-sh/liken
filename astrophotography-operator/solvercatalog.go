package main

// What catalog a solver's pod has open. The pod's catalog is an image, so
// it never changes, and the operator asks each pod once.
//
// The request goes to the pod's IP address, not to the Service, because
// the answer is about one pod. The Service also routes to a new pod only
// after the endpoints controller adds it, some time after the pod becomes
// Ready, and until then a request through the Service fails.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/solver"
)

// catalogTimeout is how long one request for a catalog waits. A pod
// answers at once, also while it solves a frame.
const catalogTimeout = 10 * time.Second

// catalogRead is the state of the read of one pod's catalog.
type catalogRead struct {
	// catalog is nil until the pod answers.
	catalog *solver.Catalog
	// failure is the error of the last request.
	failure error
	stop    context.CancelFunc
}

// catalog returns the catalog of a ready pod. The first call for a pod
// starts the read. Until the pod answers, it returns nil, or the error of
// the last request.
func (loop *solverLoop) catalog(ctx context.Context, o *operator, p *podObject) (*solver.Catalog, error) {
	loop.mu.Lock()
	defer loop.mu.Unlock()
	read, exists := loop.reads[p.Metadata.UID]
	if !exists {
		reading, stop := context.WithCancel(ctx)
		read = &catalogRead{stop: stop}
		loop.reads[p.Metadata.UID] = read
		url := "http://" + net.JoinHostPort(p.Status.PodIP, strconv.Itoa(solver.Port)) + solver.PathCatalog
		loop.running.Go(func() { loop.read(reading, o, read, p.Metadata.Name, url) })
	}
	return read.catalog, read.failure
}

// read asks a pod for its catalog until it answers or ctx ends. Nothing
// in the cluster changes when a pod that failed can answer again, so the
// next try comes after retryAfter.
func (loop *solverLoop) read(ctx context.Context, o *operator, read *catalogRead, pod, url string) {
	for {
		var catalog solver.Catalog
		try, cancel := context.WithTimeout(ctx, catalogTimeout)
		err := o.peer(try, http.MethodGet, url, nil, &catalog)
		cancel()
		if ctx.Err() != nil {
			return
		}
		loop.mu.Lock()
		if err == nil {
			read.catalog, read.failure = &catalog, nil
		} else {
			read.failure = fmt.Errorf("reading the catalog of pod %s: %w", pod, err)
		}
		loop.mu.Unlock()
		o.changed.notify()
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryAfter):
		}
	}
}

// forget stops the read of each pod that no Solver reports.
func (loop *solverLoop) forget(current map[string]bool) {
	loop.mu.Lock()
	defer loop.mu.Unlock()
	for uid, read := range loop.reads {
		if !current[uid] {
			read.stop()
			delete(loop.reads, uid)
		}
	}
}

// wait returns when every goroutine that reads a catalog has stopped.
func (loop *solverLoop) wait() { loop.running.Wait() }
