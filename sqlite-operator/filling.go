package main

import (
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// filling says which comparisons can make a copy ready. One proves only that this copy
// has what the peer had at its begin. The first one of a slow node can take half an hour
// while others write, and then it proves very little. So a comparison counts when it was
// short, or when it began after a long one had ended. The second one has to bring only
// what came during the first. A third is not needed, so no copy waits for a
// moment without edits.
//
// A row that the peer can never send, or never take, is left out each time. So when two in
// a row leave out rows, the second is taken like one that left out nothing. The pause of
// Pace.LeftOut between them is for a row that comes when it is repaired on the peer.
type filling struct {
	counts map[string]bool  // the peers with a comparison that counts
	sound  map[string]bool  // whether the peer had lost nothing in it
	left   map[string]int64 // when the last one ended, if it left out rows
	ended  map[string]int64 // when the first long one with a peer ended
	whole  int64            // the same, of any durable peer that was whole
}

// compared takes a comparison that needs no other schema here. The time of the clock is
// the one of its end.
func (f *filling) compared(c *catching, r replica.Compared) {
	w, now := c.l.wants, c.l.clock.last
	if f.counts == nil {
		f.counts, f.sound, f.left, f.ended = map[string]bool{}, map[string]bool{}, map[string]int64{}, map[string]int64{}
	}
	took := time.Duration(now-r.Begun) * time.Millisecond
	after := func(end int64) bool { return end != 0 && r.Begun >= end }
	long := took > c.l.d.agent.cfg.Pace.Fresh
	enough := r.Complete || r.Whole && after(f.left[r.Peer])
	counts := enough && (!long || after(f.ended[r.Peer]) || after(f.whole))
	c.l.d.log.Info("Compared the rows before the copy was ready", "peer", r.Peer, "began", millis(r.Begun).UTC(), "after", took, "rows", r.Rows, "complete", r.Complete, "peerWhole", r.Whole, "counts", counts)
	delete(f.left, r.Peer)
	if !r.Complete {
		f.left[r.Peer] = now
	}
	durable := w.facts.Peers[r.Peer]
	if long && f.ended[r.Peer] == 0 {
		f.ended[r.Peer] = now
	}
	if long && durable && f.whole == 0 && (r.Whole || w.facts.Whole) {
		f.whole = now
	}
	if !enough {
		return // It takes nothing back, and catching asks for the next one.
	}
	f.counts[r.Peer], f.sound[r.Peer] = counts, r.Whole
	switch {
	case !counts && w.facts.fillsFrom(r.Peer):
		c.again[r.Peer] = time.Now()
	case counts && !r.Complete:
		c.l.d.log.Warn("The copy no longer waits for rows that two comparisons left out", "peer", r.Peer, "differingRows", r.Rows)
	}
}

// ready says whether the comparisons are enough for a program to expect the data here. It
// needs one with a durable copy that has everything itself, because one that fills has as
// little as this copy. When this copy has everything, any durable one will do: it can only
// have newer edits. When no durable copy has everything, there is no more to have than in
// all of them. With no other durable copy, it needs every copy. unsure is whether there can
// be a copy that is not among the peers.
func (f *filling) ready(c *catching, unsure bool) (ready bool, message string) {
	facts := c.l.wants.facts
	missing, durableMissing := false, false
	for peer, durable := range facts.Peers {
		if durable && f.counts[peer] && (f.sound[peer] || facts.Whole) {
			return true, "The copy compared its rows with a durable copy"
		}
		missing = missing || !f.counts[peer]
		durableMissing = durableMissing || durable && !f.counts[peer]
	}
	switch durable := facts.otherDurable(); {
	case durable && (durableMissing || unsure):
		return false, "The copy waits for a comparison with a durable copy that has everything itself"
	case durable:
		return true, "The copy compared its rows with every durable copy"
	case missing || unsure:
		return false, "The copy waits for a comparison with every other copy"
	}
	return true, "The copy compared its rows with every other copy"
}
