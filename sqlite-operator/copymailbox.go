package main

import (
	"context"
	"slices"
	"sync"
	"time"
)

// mailbox has what waits for the goroutine of a copy. Nobody who puts
// something in it waits. A state replaces the earlier one, and only the
// messages of a peer have a limit, because a lost message is repaired.
type mailbox struct {
	mu    sync.Mutex
	wake  chan struct{}
	asks  []func(*live) error
	wants *wants
	in    []inbound
	bytes map[string]int
	end   ending
	// ended ends with finish, for the work that can take long before the copy
	// is open.
	ended  context.Context
	setEnd context.CancelFunc
}

type inbound struct {
	from string
	body []byte
}

type ending int

const (
	goOn ending = iota
	stopNow
	retireNow // the Database is gone
	removeNow // the DatabaseCopy is gone, and nothing is lost with the copy
)

// wants is what the agent wants a copy to be.
type wants struct {
	facts   facts
	links   map[string]link
	mounted bool
	gone    bool // the Database is gone
	// unlinked is before the agent links to its peers, and has their list.
	unlinked bool
	// silent has the nodes of the peer list that do not speak. holders has
	// the nodes that do not either, and had a DatabaseCopy when the census
	// began. Neither has a node of facts.Peers. See awaycopies.go.
	silent, holders []string
	census          time.Time
	uncounted       time.Time // when the last list began that failed
}

// inboundBytes is what one peer can have in the mailbox of one copy. It is
// more than the peer sends without a receipt.
const inboundBytes = 4 << 20

func newMailbox() *mailbox {
	b := &mailbox{wake: make(chan struct{}, 1), bytes: map[string]int{}}
	b.ended, b.setEnd = context.WithCancel(context.Background())
	return b
}

// do runs f on the goroutine of the copy, while the copy is open.
func (b *mailbox) do(f func(*live) error) {
	b.mu.Lock()
	b.asks = append(b.asks, f)
	b.mu.Unlock()
	nudge(b.wake)
}

// putBack gives back what the copy did not run, in front of what came since.
func (b *mailbox) putBack(asks []func(*live) error) {
	if len(asks) == 0 {
		return
	}
	b.mu.Lock()
	b.asks = append(slices.Clone(asks), b.asks...)
	b.mu.Unlock()
	nudge(b.wake)
}

func (b *mailbox) want(w *wants) {
	b.mu.Lock()
	b.wants = w
	b.mu.Unlock()
	nudge(b.wake)
}

func (b *mailbox) receive(from string, body []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bytes[from] > 0 && b.bytes[from]+len(body) > inboundBytes {
		return false
	}
	b.bytes[from] += len(body)
	b.in = append(b.in, inbound{from, body})
	nudge(b.wake)
	return true
}

func (b *mailbox) finish(how ending) {
	b.mu.Lock()
	b.end = max(b.end, how)
	b.mu.Unlock()
	b.setEnd()
	nudge(b.wake)
}

type work struct {
	asks  []func(*live) error
	wants *wants
	in    []inbound
	end   ending
	more  bool
}

// take gives everything except the messages over the limit, so a flood of
// them does not keep a program waiting.
func (b *mailbox) take(messages int) work {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := work{asks: b.asks, wants: b.wants, end: b.end}
	b.asks, b.wants = nil, nil
	n := min(messages, len(b.in))
	w.in, b.in = b.in[:n:n], b.in[n:]
	for _, m := range w.in {
		if b.bytes[m.from] -= len(m.body); b.bytes[m.from] == 0 {
			delete(b.bytes, m.from)
		}
	}
	if len(b.in) == 0 {
		b.in = nil
	}
	w.more = len(b.in) > 0
	return w
}

// board shows the state of a copy to every other goroutine. They never wait
// for the copy, which can be busy with a long merge.
type board struct {
	mu      sync.Mutex
	state   shown
	changed chan struct{}
}

func newBoard() *board { return &board{changed: make(chan struct{})} }

func (b *board) read() shown {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

func (b *board) update(f func(*shown)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.state)
	close(b.changed)
	b.changed = make(chan struct{})
}

// wait returns when done accepts the state. After the end of ctx it returns
// the last state too.
func (b *board) wait(ctx context.Context, done func(shown) bool) (shown, error) {
	for {
		b.mu.Lock()
		state, changed := b.state, b.changed
		b.mu.Unlock()
		if done(state) {
			return state, nil
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-changed:
		}
	}
}
