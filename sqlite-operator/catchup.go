package main

import (
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// catching answers the question "does this copy have every edit that was
// durable when I asked?" An edit is durable when C copies have it, C being
// Database.spec.durable.copies. Of D durable copies, any D - C + 1 have one
// in common with those C, so a comparison with that many finds the edit.
//
// Which nodes have a durable copy is known from the peers, and from the list
// of the DatabaseCopies for a node that is away. See awaycopies.go.
//
// This holds only for a copy that still has what it confirmed. So a copy
// counts when it is whole: it caught up once since its file was new, or since
// damage took a row. A copy that is not whole catches up in this way too, or by
// a comparison with every other durable copy, because then it has all there is.
//
// There are two marks for this. The core has State.Whole in the file, and ends it
// in the transaction that finds the damage. The agent has facts.Whole, which it
// tells the other agents, and which also ends when the file is another one or an
// older one. facts.Whole is never true for long without State.Whole.
type catching struct {
	l *live
	// self is the request of the copy itself while it is not whole.
	self *request
	// opened is the one of a whole durable copy that just opened. It can have been
	// away for days. caught is whether the copy had one of these two answers since it
	// opened and since it lost something. A keeper is not ready before that, because the
	// budget counts it as a node that has everything.
	opened *request
	caught bool

	asked map[string]int64 // when a comparison was last asked for
	done  map[string]int64 // the begin of the last one that left out nothing
	sound map[string]bool  // whether the peer had lost nothing in that one
	since int64            // when this copy lost something: an earlier comparison says nothing
	left  map[string]bool  // whether the last one left out rows that need another schema
	whole map[string]int64 // since when the peer is known to be whole
	again map[string]time.Time

	said string // the nodes that the log named last
}

type request struct {
	at     int64
	since  time.Time
	by     *client
	answer func()
}

func newCatching(l *live) *catching {
	return &catching{l: l, asked: map[string]int64{}, done: map[string]int64{}, sound: map[string]bool{}, left: map[string]bool{}, whole: map[string]int64{}, again: map[string]time.Time{}}
}

func (c *catching) adopt(w *wants) {
	for peer := range w.facts.Peers {
		if !w.links[peer].whole {
			delete(c.whole, peer)
		} else if c.whole[peer] == 0 {
			c.whole[peer] = c.l.clock.now()
		}
	}
	if !w.facts.Whole && c.self == nil {
		c.lost()
	}
	switch {
	case !w.facts.Durable || c.self != nil:
		c.opened = nil
	case !c.caught && c.opened == nil:
		c.opened = &request{at: c.l.clock.now(), since: time.Now()}
	}
}

// own is what the copy itself waits for.
func (c *catching) own() *request {
	if c.self != nil {
		return c.self
	}
	return c.opened
}

// lost runs when the copy is not whole. The programs that asked before get no
// answer from a comparison that came before the loss.
func (c *catching) lost() {
	c.since = c.l.clock.now()
	c.self, c.opened, c.caught = &request{at: c.since, since: time.Now()}, nil, false
	clear(c.done)
	c.l.filling = filling{}
	c.retry()
}

// ask adds the request of a program.
func (c *catching) ask(by *client, answer func()) {
	c.l.d.catchUps = append(c.l.d.catchUps, &request{c.l.clock.now(), time.Now(), by, answer})
}

// leave ends the requests of a program that is gone.
func (c *catching) leave(by *client) {
	c.l.d.catchUps = slices.DeleteFunc(c.l.d.catchUps, func(r *request) bool { return r.by == by })
}

func (c *catching) oldest() *request {
	own := c.own()
	if len(c.l.d.catchUps) > 0 && (own == nil || c.l.d.catchUps[0].at < own.at) {
		return c.l.d.catchUps[0]
	}
	return own
}

// connected runs at each new link, which drops the comparisons before it.
func (c *catching) connected(peer string) { delete(c.asked, peer) }

func (c *catching) retry() { clear(c.asked); clear(c.again) }

func (c *catching) compared(r replica.Compared) {
	c.left[r.Peer] = r.Unknown > 0
	if r.Complete && r.Begun <= c.since {
		return
	}
	if !c.l.ready && r.Unknown == 0 && r.Begun > c.since {
		c.l.filling.compared(c, r)
	}
	switch {
	case r.Complete:
		c.done[r.Peer], c.sound[r.Peer] = r.Begun, r.Whole
		if !r.Whole && c.whole[r.Peer] != 0 {
			// It lost something just now, and its next greeting says so. When it is
			// whole again before that, no greeting comes.
			c.again[r.Peer] = time.Now().Add(c.l.d.agent.cfg.Pace.LeftOut)
		}
	case r.Unknown > 0:
		// The rows wait for a schema. The logic starts again with the next
		// schema, and that compares again. So a timer has nothing to do here.
	default:
		// A row that is damaged on the peer comes when it is repaired there.
		c.again[r.Peer] = time.Now().Add(c.l.d.agent.cfg.Pace.LeftOut)
	}
}

func (c *catching) next() (at time.Time) {
	oldest := c.oldest()
	if oldest == nil && c.l.ready {
		return time.Time{}
	}
	for _, t := range c.again {
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	if oldest == nil {
		return at
	}
	if late := oldest.since.Add(c.l.d.agent.cfg.Pace.Late); time.Now().Before(late) && (at.IsZero() || late.Before(at)) {
		at = late
	}
	return at
}

// has reports whether the copy has every edit that was durable at the time
// of the request, and which durable nodes it did not compare with yet.
func (c *catching) has(r *request) (ok bool, missing []string) {
	w := c.l.wants
	missing = w.strangers(r.since)
	durable, counted, compared := len(missing), 0, 0
	if w.facts.Durable {
		durable++
		if w.facts.Whole {
			counted++
		}
	}
	for peer, isDurable := range w.facts.Peers {
		if !isDurable {
			continue
		}
		durable++
		if c.done[peer] <= r.at {
			missing = append(missing, peer)
			continue
		}
		compared++
		if since := c.whole[peer]; since != 0 && c.done[peer] > since && c.sound[peer] {
			counted++
		}
	}
	slices.Sort(missing)
	if r == c.self && (!w.facts.Registered || !w.census.After(r.since)) {
		return false, missing // The peers rely on the mark, so it needs the list.
	}
	if w.unlinked || !w.census.After(r.since) && !w.uncounted.After(r.since) {
		// A durable copy can be new, and this agent has not heard of it. Its edits
		// can be durable already. Only a list that began after the question has it,
		// or with no API server, the list of the peers.
		return false, missing
	}
	if len(missing) == 0 {
		return true, nil
	}
	copies := w.facts.Copies
	return copies > 0 && compared > 0 && counted >= max(1, durable-copies+1), missing
}

// step answers what it can, and asks for the comparisons of the rest.
func (c *catching) step() error {
	for peer, at := range c.again {
		if !time.Now().Before(at) {
			delete(c.again, peer)
			delete(c.asked, peer)
			if !c.l.ready && c.l.wants.facts.fillsFrom(peer) {
				// The copy is not ready without it, also when it has caught up.
				c.asked[peer] = c.l.clock.now()
				if err := c.l.compare(peer); err != nil {
					return err
				}
			}
		}
	}
	if c.self != nil {
		c.l.d.askCensus(c.self.since)
		if ok, _ := c.has(c.self); ok {
			if err := c.becomeWhole(); err != nil {
				return err
			}
		}
	}
	if c.opened != nil {
		if ok, _ := c.has(c.opened); ok {
			c.opened, c.caught = nil, true
		} else {
			c.l.d.askCensus(c.opened.since)
		}
	}
	c.l.d.catchUps = slices.DeleteFunc(c.l.d.catchUps, func(r *request) bool {
		ok, _ := c.has(r)
		if ok {
			r.answer()
			return true
		}
		c.l.d.askCensus(r.since)
		return false
	})
	newest := int64(0)
	if own := c.own(); own != nil {
		newest = own.at
	}
	if n := len(c.l.d.catchUps); n > 0 {
		newest = max(newest, c.l.d.catchUps[n-1].at)
	}
	if newest == 0 {
		c.said = ""
		return nil
	}
	for peer, durable := range c.l.wants.facts.Peers {
		// A peer that became whole later counts after another comparison.
		after := max(newest, c.whole[peer])
		if _, up := c.l.linked[peer]; !durable || !up || c.asked[peer] > after {
			continue
		}
		if c.done[peer] > after && (c.sound[peer] || c.whole[peer] == 0) {
			continue
		}
		now := c.l.clock.now()
		c.asked[peer] = now
		if err := c.l.event(c.l.copy.Compare(now, peer)); err != nil {
			return err
		}
	}
	return nil
}

// becomeWhole sets both marks. The file has the rows and the mark of the core
// before the agent says it to anybody.
func (c *catching) becomeWhole() error {
	self := c.self
	if err := c.l.event(c.l.copy.SetWhole(c.l.clock.now())); err != nil {
		return err
	}
	if c.self != self {
		return nil // The same event found damage.
	}
	if err := c.l.sync(); err != nil {
		return err
	}
	c.self = nil
	if err := c.l.d.mark(func(f *facts) { f.Whole = true }); err != nil {
		return err
	}
	c.l.wants.facts.Whole, c.caught = true, true
	return nil
}

// behind is why a keeper is not ready yet, and empty when it can be.
func (c *catching) behind() string {
	own := c.own()
	if own == nil {
		return ""
	}
	message := "The copy has not caught up with the durable copies since it opened or lost something"
	if _, missing := c.has(own); len(missing) > 0 {
		message += ". It waits for the ones on these nodes: " + short(missing)
	}
	return message
}

// late names the durable nodes that hold up a request for long, and logs
// them once. schema has those whose rows need another schema here.
func (c *catching) late() (missing, schema []string) {
	oldest := c.oldest()
	if oldest == nil || time.Since(oldest.since) < c.l.d.agent.cfg.Pace.Late {
		return nil, nil
	}
	_, missing = c.has(oldest)
	if said := strings.Join(missing, ", "); said != c.said && said != "" {
		c.said = said
		c.l.d.log.Warn("The copy waits for durable copies to catch up", "nodes", said)
	}
	for _, name := range missing {
		if c.left[name] {
			schema = append(schema, name)
		}
	}
	return missing, schema
}
