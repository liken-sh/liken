package peers

import (
	"context"
	"sync"
)

// One writer owns this node's outgoing stream. The gate serializes
// callbacks independently of the queue lock, so Send from a callback
// never waits for the callback itself.
type link struct {
	*Mesh
	node                  string
	ctx, owner            context.Context
	stop                  context.CancelFunc
	gate                  chan struct{}
	wake, changed, report chan struct{}

	mu                 sync.Mutex
	member             Member
	q                  queue
	live, gap, pending bool
	interrupt          context.CancelFunc
	inbound            context.CancelFunc
}

func newLink(parent context.Context, m *Mesh, v Member) *link {
	ctx, cancel := context.WithCancel(parent)
	return &link{
		Mesh: m, node: v.Node, member: v, ctx: ctx, owner: parent, stop: cancel,
		gate: make(chan struct{}, 1), wake: make(chan struct{}, 1),
		changed: make(chan struct{}, 1), report: make(chan struct{}, 1),
	}
}

func (p *link) update(v Member) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if sameMember(v, p.member) {
		return
	}
	if p.member.PodUID != v.PodUID && p.inbound != nil {
		p.inbound()
	}
	p.member = v
	if p.interrupt != nil {
		p.interrupt()
	}
	signal(p.changed)
}

// lose coalesces a socket error and failed retries until a peer accepts a
// fresh hello.
func (p *link) lose() {
	p.q = queue{}
	signal(p.report)
	if !p.gap {
		p.pending = true
		p.gap = true
	}
}

// Stop accepting work before releasing the membership lock. A later
// callback on this node, even after a rapid rejoin, must follow Lost.
func (p *link) remove() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.live || p.q.bytes > 0 {
		p.lose()
	}
	p.stop()
}

func (p *link) notify(ctx context.Context, f func(context.Context)) error {
	// Bound owner backpressure, including waiting for an older connection's
	// last callback. Owners must return when their context ends.
	ctx, cancel := context.WithTimeout(ctx, idleLimit)
	defer cancel()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.gate <- struct{}{}:
	}
	defer func() { <-p.gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	pending := p.pending
	p.pending = false
	p.mu.Unlock()
	if pending {
		// Replacement cancels an inbound callback, but must not cancel
		// notification of a gap on the independent outgoing stream.
		loss, finish := context.WithTimeout(p.owner, idleLimit)
		p.cfg.Lost(loss, p.node)
		finish()
	}
	if f != nil && ctx.Err() == nil {
		f(ctx)
	}
	return ctx.Err()
}

// Report changes even when dial is in backoff or a write is stalled.
// Coalesce gauge samples so a producer never waits on the observer.
func (p *link) reports() {
	defer p.observeQueue(0)
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-p.report:
			p.mu.Lock()
			n, pending := p.q.bytes, p.pending
			p.mu.Unlock()
			p.observeQueue(n)
			if pending {
				p.notify(p.ctx, nil)
			}
		}
	}
}

func (p *link) observeQueue(n int) {
	if o := p.cfg.Observer; o != nil {
		o.Queue(p.node, n)
	}
}

func (p *link) count(sent, received int) {
	if o := p.cfg.Observer; o != nil {
		o.Bytes(p.node, sent, received)
	}
}
