package main

// A fake of a reservation's outbox pod. It responds to GET /outbox with the
// free bytes a test sets and the frames the fake camera saved, deletes
// a centering frame on DELETE /centering/<FRAMEID>, and records the
// host of each request, which is the outbox pod's Service name. It passes
// every other request, such as a star extraction or a solve, on to the
// fake peers, because the operator sends all requests through one
// client.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

type fakeOutbox struct {
	server *apiservertest.Server
	peers  *fakePeers

	mu     sync.Mutex
	free   int64
	frames []string
	hosts  []string
	// deleted lists the FRAMEID of each centering frame the operator
	// deleted, in order.
	deleted []string
	// refuseDeletes makes each delete of a centering frame return 500,
	// as an outbox pod that cannot write the outbox does.
	refuseDeletes bool
	// down makes requests return 503, as a pod that is not ready
	// does. garbled makes them return a body that is not JSON.
	down, garbled bool
	// refusals is the number of the next requests for the outbox that
	// return 503, each with another text.
	refusals int
}

func startFakeOutbox(t *testing.T) *fakeOutbox {
	f := &fakeOutbox{free: 1 << 40, peers: newFakePeers()}
	f.server = apiservertest.Start(t, f)
	return f
}

func (f *fakeOutbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	frameID, deleting := strings.CutPrefix(r.URL.Path, outbox.PathCentering)
	if r.URL.Path != outbox.PathOutbox && !deleting {
		f.peers.ServeHTTP(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, r.Host)
	switch {
	case deleting && f.refuseDeletes:
		http.Error(w, "removing the frame: read-only file system", http.StatusInternalServerError)
	case deleting && r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, frameID)
		f.frames = slices.DeleteFunc(f.frames, func(p string) bool { return path.Base(p) == frameID+outbox.Extension })
		w.WriteHeader(http.StatusNoContent)
	case f.down || r.Method != http.MethodGet:
		http.Error(w, "the outbox pod is not ready", http.StatusServiceUnavailable)
	case f.refusals > 0:
		f.refusals--
		http.Error(w, fmt.Sprintf("the connection %d was reset", f.refusals), http.StatusServiceUnavailable)
	case f.garbled:
		_, _ = w.Write([]byte("<html>"))
	default:
		// The outbox pod lists the frames in the targets' directories and
		// omits the centering frames.
		frames := slices.DeleteFunc(slices.Clone(f.frames), func(p string) bool { return strings.Contains(p, "/"+outbox.Centering+"/") })
		_ = json.NewEncoder(w).Encode(outbox.ContentsResponse{FreeBytes: f.free, Frames: slices.Sorted(slices.Values(frames))})
	}
}

// set applies a change to the fake while holding its lock.
func (f *fakeOutbox) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// save adds a frame to the outbox, by its path relative to the outbox
// root.
func (f *fakeOutbox) save(path string) { f.set(func() { f.frames = append(f.frames, path) }) }

func (f *fakeOutbox) setFree(free int64) { f.set(func() { f.free = free }) }

func (f *fakeOutbox) outboxFrames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.frames)
}

func (f *fakeOutbox) requestHosts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.hosts)
}

func (f *fakeOutbox) deletions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.deleted)
}
