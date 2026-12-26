package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"

	"github.com/liken-sh/liken/sqlite-operator/peers"
	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// otherAgent is the agent of another node.
type otherAgent struct {
	up bool // our link to it is accepted
	// link numbers the present pair of links. It rises when either one
	// starts, because messages can be lost between.
	link  uint64
	told  bool // it sent a greeting on its link to us
	last  uint64
	holds map[uid]holding
	since map[uid]uint64 // the number of the link when it named the copy
}

// link is what a copy knows about the way to a peer.
type link struct {
	id      uint64
	up      bool
	durable bool
	whole   bool
	// closed is whether the agent is there and its copy is closed.
	closed bool
	// schema is the checksum of the one that the copy of the peer uses.
	schema string
}

func (a *nodeAgent) other(name string) *otherAgent {
	n := a.others[name]
	if n == nil {
		n = &otherAgent{holds: map[uid]holding{}, since: map[uid]uint64{}}
		a.others[name] = n
	}
	return n
}

func (a *nodeAgent) nextLink() uint64 {
	a.links++
	return a.links
}

// hello gives the first message on a link.
func (a *nodeAgent) hello(context.Context, string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.greet().encode()
}

// greet needs the lock.
func (a *nodeAgent) greet() greeting {
	a.revision++
	g := greeting{Protocol: replica.Protocol, Revision: a.revision, Copies: map[uid]holding{}}
	for u, d := range a.databases {
		if d.facts.Registered {
			g.Copies[u] = holding{Durable: d.facts.Durable, Whole: d.facts.Whole, Closed: !d.isOpen, Schema: d.schema}
		}
	}
	return g
}

// announce tells every agent what this one has, when that changed. An agent
// with no link gets it in the queue or in the next hello. It needs the lock.
func (a *nodeAgent) announce() {
	g := a.greet()
	said := g
	said.Revision = 0
	if now := said.encode(); !bytes.Equal(now, a.said) {
		a.said = now
	} else {
		return
	}
	for _, m := range a.mesh.Members() {
		if m.Node != a.cfg.Node && !a.mesh.Send(m.Node, peers.Message{Body: envelope(uid{}, g.encode()), First: true}) {
			slog.Debug("Could not queue a greeting", "node", m.Node)
		}
	}
}

func (a *nodeAgent) connected(_ context.Context, name string, hello []byte) {
	g, err := decodeGreeting(hello)
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.other(name)
	n.last = 0 // Another life of the agent starts its revisions again.
	if err != nil {
		a.refuse(name, err)
		return
	}
	n.link = a.nextLink()
	a.greeted(name, n, g)
}

// refuse ends the contact with an agent that speaks another protocol, until
// its next hello. Its copies stay in the lists.
func (a *nodeAgent) refuse(name string, err error) {
	reason := "InvalidGreeting"
	if errors.Is(err, replica.ErrProtocol) {
		reason = "OtherProtocol"
	}
	slog.Error("Cannot talk to an agent", "node", name, "error", err)
	a.metrics.Refused(reason)
	n := a.other(name)
	n.told, n.holds = false, map[uid]holding{}
	a.tellAll()
}

// greeted takes what a node has. It needs the lock.
func (a *nodeAgent) greeted(name string, n *otherAgent, g greeting) {
	if n.told && g.Revision <= n.last {
		return
	}
	n.told, n.last = true, g.Revision
	for u := range g.Copies {
		if had, known := n.holds[u]; !known || had.Closed {
			n.since[u] = a.nextLink()
		}
	}
	n.holds = g.Copies
	maps.DeleteFunc(n.since, func(u uid, _ uint64) bool { _, has := n.holds[u]; return !has })
	for u, d := range a.databases {
		// The node itself says that it has no copy, so nothing is left there
		// to wait for.
		if h, has := g.Copies[u]; has {
			d.facts.Peers[name] = h.Durable
		} else {
			delete(d.facts.Peers, name)
		}
	}
	if n.up {
		a.unfollow(name)
	}
	a.tellAll()
}

func (a *nodeAgent) membersChanged() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tellAll()
}

func (a *nodeAgent) accepted(_ context.Context, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := a.other(name)
	n.up, n.link = true, a.nextLink()
	if n.told {
		a.unfollow(name)
	}
	a.tellAll()
}

func (a *nodeAgent) lostLink(_ context.Context, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.other(name).up = false
	for _, d := range a.databases {
		d.census.outdate() // Nobody followed the node while it spoke.
	}
	a.tellAll()
}

func (a *nodeAgent) message(_ context.Context, from string, body []byte) {
	u, inner, ok := open(body)
	if !ok {
		a.metrics.drop("Invalid")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if u == (uid{}) {
		g, err := decodeGreeting(inner)
		if err != nil {
			a.refuse(from, err)
			return
		}
		a.greeted(from, a.other(from), g)
		return
	}
	d := a.databases[u]
	if d == nil {
		a.metrics.drop("NoCopy")
		return
	}
	if !d.box.receive(from, inner) {
		a.metrics.drop("Overflow")
	}
}

func (a *nodeAgent) tellAll() {
	for _, d := range a.databases {
		a.tell(d)
	}
}

// tell gives a copy the present facts. It needs the lock.
func (a *nodeAgent) tell(d *database) {
	w := &wants{facts: d.facts.clone(), links: map[string]link{}, mounted: a.mounted[d.uid], gone: d.gone, unlinked: !a.linked || !a.mesh.Known()}
	for name, durable := range d.facts.Peers {
		n := a.others[name]
		if n == nil {
			continue
		}
		h, has := n.holds[d.uid]
		w.links[name] = link{id: max(n.link, n.since[d.uid]), up: n.up && n.told && has && !h.Closed && d.facts.Registered, durable: durable, whole: h.Whole, closed: has && h.Closed, schema: h.Schema}
	}
	a.strange(d, w)
	d.box.want(w)
}

// knowsItsCopies reports whether the agent can link before it has read the
// DatabaseCopies of its node.
//
// Somebody who deletes a DatabaseCopy or a Node says that the machine is off and
// its copy gone, and then no other node waits for what this copy confirmed. So
// after a boot, the agent has to see the object before it confirms anything. A
// kubelet that starts without the API server starts no pods, so this costs
// little. The peers see a silent node meanwhile, and count it.
//
// In the same boot the machine was not off, so the agent goes on through an
// outage of the API server. A machine that was suspended was not off either.
func (a *nodeAgent) knowsItsCopies(saved []facts) bool {
	return !slices.ContainsFunc(saved, func(f facts) bool { return f.unread || f.Registered && f.Boot != a.cfg.BootID })
}

// link lets the links start. It needs the lock.
func (a *nodeAgent) link() {
	if !a.linked {
		a.linked = true
		close(a.linking)
	}
}
