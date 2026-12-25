package main

// storechanges.go is how the followers of one storeFile share a connection to
// the agent. A phase of a library Job follows up to eight tables, and a Job has
// about ten phases. The agent takes 256 connections from all programs of its
// machine, so a connection for each table would use them up with a few Jobs.

import (
	"context"
	"sync"

	"github.com/liken-sh/liken/sqlite-operator/notify"
)

// storeChanges is the zero value for a storeFile that nobody follows.
type storeChanges struct {
	mutex  sync.Mutex
	stream *changeStream
}

// changeStream is one connection, and those who listen to it. The mutex of its
// storeChanges guards it.
type changeStream struct {
	// Each listener has a channel for one mark.
	listeners map[chan struct{}]bool
	latest    notify.State
	known     bool
	err       error
	stop      context.CancelFunc
	done      chan struct{}
}

// follow calls told as notify.Client.Follow does. The first follower opens the
// connection, and the last one closes it.
func (c *storeChanges) follow(ctx context.Context, agent *notify.Client, told func(notify.State) error) error {
	marked := make(chan struct{}, 1)
	stream := c.join(agent, marked)
	defer c.leave(stream, marked)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-marked:
		}
		c.mutex.Lock()
		now, err := stream.latest, stream.err
		c.mutex.Unlock()
		if err != nil {
			return err
		}
		if err := told(now); err != nil {
			return err
		}
	}
}

func (c *storeChanges) join(agent *notify.Client, marked chan struct{}) *changeStream {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.stream == nil {
		listening, stop := context.WithCancel(context.Background())
		c.stream = &changeStream{listeners: map[chan struct{}]bool{}, stop: stop, done: make(chan struct{})}
		go c.listen(listening, agent, c.stream)
	}
	c.stream.listeners[marked] = true
	if c.stream.known {
		markChanged(marked)
	}
	return c.stream
}

func (c *storeChanges) leave(stream *changeStream, marked chan struct{}) {
	c.mutex.Lock()
	delete(stream.listeners, marked)
	last := len(stream.listeners) == 0
	if last && c.stream == stream {
		c.stream = nil
	}
	c.mutex.Unlock()
	if last {
		stream.stop()
		<-stream.done
	}
}

func (c *storeChanges) listen(ctx context.Context, agent *notify.Client, stream *changeStream) {
	defer close(stream.done)
	err := agent.Follow(ctx, func(now notify.State) error {
		c.mutex.Lock()
		defer c.mutex.Unlock()
		stream.latest, stream.known = now, true
		stream.markAll()
		return nil
	})
	c.mutex.Lock()
	defer c.mutex.Unlock()
	stream.err = err
	stream.markAll()
	// A follower that tries again gets another connection.
	if c.stream == stream {
		c.stream = nil
	}
}

func (s *changeStream) markAll() {
	for marked := range s.listeners {
		markChanged(marked)
	}
}
