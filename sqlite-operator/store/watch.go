package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Commit reports that another process committed. One report can stand for
// several commits.
type Commit struct {
	// Seq is the change counter after the last commit.
	Seq int64
	// Rescan is whether a commit could have been missed, because the kernel
	// dropped events or the log is gone. The counter then proves nothing.
	Rescan bool
	// Err is why the copy could not be read. ErrReplaced means that the log
	// was deleted or replaced: close the store and open it again.
	Err error
}

// merge keeps the report of the earlier commit in the later one.
func (c Commit) merge(later Commit) Commit {
	return Commit{Seq: later.Seq, Rescan: c.Rescan || later.Rescan, Err: errors.Join(c.Err, later.Err)}
}

// Watch reports each commit of another process that changed a replicated
// row, starting with the commits since Open. It does not report the merges
// of this store. The channel closes when ctx ends and the watch is gone. A
// reader that is slow gets one report for everything since the last one.
func (s *Store) Watch(ctx context.Context) (<-chan Commit, error) {
	w, err := newLogWatch(s.files.path() + "-wal")
	if err != nil {
		return nil, fmt.Errorf("watching the log of the copy: %w", err)
	}
	out := make(chan Commit)
	go func() {
		defer close(out)
		defer w.close()
		s.report(ctx, w.events, out)
	}()
	return out, nil
}

func (s *Store) report(ctx context.Context, events <-chan logEvent, out chan<- Commit) {
	// The end of the store or of the watch also ends a wait for a program.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	var pending *Commit
	var again <-chan time.Time
	pause := time.Duration(0)
	look := func(event logEvent) {
		commit, report, settled := s.look(event)
		if again = nil; !settled {
			pause = max(time.Millisecond, 2*pause)
			again = time.After(pause)
		}
		if !report {
			return
		}
		if pending != nil {
			commit = pending.merge(commit)
		}
		pending = &commit
	}
	// The watch exists now, so this read finds what came before it.
	look(logEvent{})
	for {
		var send chan<- Commit
		var next Commit
		if pending != nil {
			send, next = out, *pending
		}
		select {
		case <-ctx.Done():
			return
		case send <- next:
			pending = nil
		case <-s.seen.signal:
			look(logEvent{})
		case <-again:
			look(logEvent{})
		case event, ok := <-events:
			if !ok {
				return
			}
			pause = 0
			look(event)
		}
	}
}

// look compares the counter. A program writes the log before its commit is visible, and
// holds the write lock until it is. That brings no event, because the memory that shows it
// is mapped. So settled is whether the lock was free after the event, and otherwise the
// caller looks again, after twice as long each time. It does not wait for the lock, because
// a program can take it again at once and keep it.
func (s *Store) look(event logEvent) (commit Commit, report, settled bool) {
	settled, err := s.readCounter()
	counter, changed := s.seen.take()
	err = s.prove(err)
	if event.gone {
		err = errors.Join(err, ErrReplaced)
	}
	failed := event.lost || event.gone || err != nil
	return Commit{Seq: counter, Rescan: failed, Err: err}, changed || failed, settled || err != nil
}

func (s *Store) readCounter() (settled bool, err error) {
	s.reading.Lock()
	err = s.reader.guard(func() (err error) { settled, err = s.reader.nobodyWrites(); return damage(err) })
	s.reading.Unlock()
	if err != nil {
		return false, err
	}
	return settled, s.view(func(t replica.Tx) error {
		state, err := t.State()
		if err == nil {
			s.seen.shown(state.Seq)
		}
		return err
	})
}

// logEvent is what a batch of inotify events means.
type logEvent struct {
	lost bool // the queue of the kernel overflowed
	gone bool // the log was deleted, moved, or made again
}

func (e logEvent) merge(o logEvent) logEvent {
	return logEvent{lost: e.lost || o.lost, gone: e.gone || o.gone}
}
