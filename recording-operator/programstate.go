package main

// What the operator knows about the programs that play for a Recorder, the
// splitter and the player: how the pod is, and what the program in it says. Each
// of them serves its state as a stream of JSON lines like the recorder's, and
// sends a line at least each second.

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// programPod returns the newest pod of a program's Deployment, and why the
// program doesn't run in it. starting is the reason for a pod that can still
// start by itself.
func (o *operator) programPod(r *recording.Recorder, component, name, container, starting string) (*pod, *waiting, error) {
	p := o.newestPod(r.Metadata.Namespace, component, name)
	if p == nil {
		refused, err := o.podRefused(r.Metadata.Namespace, name)
		if refused == nil {
			refused = &waiting{starting, fmt.Sprintf("The Deployment %s has no pod yet", name)}
		}
		return nil, refused, err
	}
	if message := o.unplaced(p); message != "" {
		return p, &waiting{reasonUnschedulable, fmt.Sprintf("The scheduler can't place the pod %s: %s", p.Name, message)}, nil
	}
	status := containerStatus(p, container)
	if status.State.Running != nil && p.Status.Phase == corev1.PodRunning && p.Status.PodIP != "" {
		return p, nil, nil
	}
	if stuck := o.cantStart(p, status); stuck != nil {
		return p, stuck, nil
	}
	return p, &waiting{starting, fmt.Sprintf("The pod %s is starting", p.Name)}, nil
}

// programSilence is how long a program can say nothing before its reader
// connects again.
const programSilence = 5 * time.Second

// programState is one line of such a stream. differs reports whether the
// operator has to do something about the change to the next one.
type programState[T any] interface{ differs(next T) bool }

// programReading is what the operator knows about a program. state is nil
// before the first line, and failure says why there is none now.
type programReading[T any] struct {
	state   *T
	failure error
}

// programReader follows the state of one program.
type programReader[T programState[T]] struct {
	address string
	cancel  context.CancelFunc
	done    chan struct{}

	mu   sync.Mutex
	held programReading[T]
}

func (r *programReader[T]) read() programReading[T] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held
}

// change stores a reading, and reports whether the operator has to act on it.
func (r *programReader[T]) change(next programReading[T]) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	last := r.held
	if next.state == nil {
		next.state = last.state
	}
	r.held = next
	return (last.failure == nil) != (next.failure == nil) || last.state == nil && next.state != nil ||
		last.state != nil && (*last.state).differs(*next.state)
}

// programReaders has one reader for each program of a kind that runs, by the
// UID of its Recorder.
type programReaders[T programState[T]] struct {
	program string
	// path is empty for /state.
	path      string
	parse     func(line []byte) (T, error)
	ctx       context.Context
	transport http.RoundTripper
	changed   func()
	running   map[string]*programReader[T]
}

func (s *programReaders[T]) follow(ctx context.Context, r *programReader[T]) {
	defer close(r.done)
	contact, delay := time.Now(), firstReconnect
	stream := lineStream{program: s.program, transport: s.transport, address: r.address, path: cmp.Or(s.path, "/state"), silence: programSilence}
	for {
		err := stream.follow(ctx, func(line []byte) error {
			state, err := s.parse(line)
			if err != nil {
				return err
			}
			contact, delay = time.Now(), firstReconnect
			if r.change(programReading[T]{state: &state}) {
				s.changed()
			}
			return nil
		})
		if ctx.Err() == nil && time.Since(contact) >= unreachableAfter && r.change(programReading[T]{failure: err}) {
			s.changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, maxReconnect)
	}
}

// read returns what a program said, and starts to follow it when it has a new
// address.
func (s *programReaders[T]) read(recorder, address string) programReading[T] {
	if held, found := s.running[recorder]; found {
		if held.address == address {
			return held.read()
		}
		s.stop(recorder)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	reader := &programReader[T]{address: address, cancel: cancel, done: make(chan struct{})}
	s.running[recorder] = reader
	go s.follow(ctx, reader)
	return programReading[T]{}
}

// newest returns what a program said last, and nil when nothing follows it.
func (s *programReaders[T]) newest(recorder string) *T {
	if held, found := s.running[recorder]; found {
		return held.read().state
	}
	return nil
}

// stop returns when the connection is closed.
func (s *programReaders[T]) stop(recorder string) {
	if held, found := s.running[recorder]; found {
		held.cancel()
		<-held.done
		delete(s.running, recorder)
	}
}

// keepOnly stops the readers of the Recorders that no longer exist.
func (s *programReaders[T]) keepOnly(existing map[string]bool) {
	for recorder := range s.running {
		if !existing[recorder] {
			s.stop(recorder)
		}
	}
}
