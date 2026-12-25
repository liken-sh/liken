package main

// reporterpace.go is when the reporter of a Database builds its reports.
//
// A report counts every gap of a library, and in a large one that takes a
// second of a CPU. The agent of the Corrosion catalog does this work in its own
// container. Here SQLite runs inside the reporter, on the file that the walk
// writes at the same time.

import (
	"context"
	"slices"
	"sync"
	"time"
)

// The rest after a round of reports is reportRest, and at least restShare times
// as long as the round took. So the reports take at most a fifth of one CPU
// while a walk writes, and a large library is reported less often than a small
// one.
const (
	reportRest = 5 * time.Second
	restShare  = 4
)

// republishInTurn builds one report at a time. A change of any table is reported
// after the rest, and the last change always is. A run that started or finished
// does not wait for the rest, because the operator starts the next Job when it
// reads that a run finished.
func (r *reporter) republishInTurn(ctx context.Context, changed <-chan struct{}) {
	wake := r.moved.wakes()
	due := changed
	var rested <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			began := time.Now()
			for _, library := range r.moved.take() {
				r.publishLibrary(ctx, library)
			}
			due, rested = nil, time.After(restAfter(time.Since(began)))
		case <-rested:
			due = changed
		case <-due:
			markChanged(r.totals.changed)
			began := time.Now()
			r.publishKnownLibraries(ctx)
			due, rested = nil, time.After(restAfter(time.Since(began)))
		}
	}
}

func restAfter(round time.Duration) time.Duration { return max(reportRest, restShare*round) }

// publishNow reports a library without a rest. In a Database, republishInTurn
// does it, so a library with ten runs is reported once for all of them.
func (r *reporter) publishNow(ctx context.Context, library string) {
	if r.inDatabase {
		r.moved.add(library)
		return
	}
	r.publishLibrary(ctx, library)
}

// movedLibraries is the set of libraries that the reporter reports next. Its
// zero value is empty.
type movedLibraries struct {
	mutex     sync.Mutex
	libraries []string
	wake      chan struct{}
}

func (m *movedLibraries) wakes() <-chan struct{} {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.channel()
}

func (m *movedLibraries) channel() chan struct{} {
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	return m.wake
}

func (m *movedLibraries) add(library string) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if !slices.Contains(m.libraries, library) {
		m.libraries = append(m.libraries, library)
	}
	markChanged(m.channel())
}

func (m *movedLibraries) take() []string {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	taken := m.libraries
	m.libraries = nil
	return taken
}
