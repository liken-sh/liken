package store

import "sync"

// seen tells the commits of other processes from those of this store. Each
// commit that matters raises the change counter, so another process
// committed exactly when the counter is not where this store left it.
type seen struct {
	mu      sync.Mutex
	counter int64
	changed bool
	// signal wakes the watcher when Update finds a change before it does.
	signal chan struct{}
}

func (s *seen) start(counter int64) {
	s.counter = counter
	s.signal = make(chan struct{}, 1)
}

// others takes the counter that a transaction with the write lock found.
func (s *seen) others(counter int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signal == nil || counter == s.counter {
		return // Open has not finished, or nobody else wrote.
	}
	s.counter, s.changed = counter, true
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

// shown takes the counter that a reader sees. That can be before the last transaction of
// this store, whose counter own already has.
func (s *seen) shown(counter int64) {
	s.mu.Lock()
	later := counter > s.counter
	s.mu.Unlock()
	if later {
		s.others(counter)
	}
}

// own takes the counter that a transaction of this store leaves. It has to know it before
// the commit, or the watch would take that for one of a program.
func (s *seen) own(counter int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counter = counter
}

// take returns whether another process wrote since the last call.
func (s *seen) take() (counter int64, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed, s.changed = s.changed, false
	return s.counter, changed
}
