package replica

import (
	"bytes"
	"slices"
)

// comparison is the state of one that this copy began. The peer keeps no
// state: each question says what it needs, and an answer names its question.
// The rows can change on both sides meanwhile. That does no harm, because a
// version is only ever replaced by a greater one, and an edit after the begin
// is not part of the claim at the end.
type comparison struct {
	begun   int64
	seq     int64 // the counter at the begin
	lostEnd int   // the position in createdLost at the begin
	stream  int   // the stream that it can give a base
	record  int   // the number of the last lost record of another node, at the begin
	// incomplete is whether the peer can lack something that this copy had. A row
	// that this copy could not take is in unknown.
	incomplete bool
	doubted    bool   // the peer said that it is not whole, or that it lost something since
	rooted     bool   // the first answer came
	losses     uint64 // TellRoot.Losses in it
	moves      uint64 // TellRoot.Moves in it
	unknown    int    // how many rows this copy could not take
	rows       int    // how many rows differed

	request  uint64 // the open question, or zero
	asked    int64  // when this copy asked it
	branches []uint8
	leaves   []uint16
	after    []byte // the place in leaves[0]
	page     []part
	want     []Key
	wanted   int // how many of want the open question has
	send     []Key

	rowsDone bool
	days     []int64
	lostAt   Sum // the place in days[0]
	sendLost []Sum
	sendDay  int64
}

// part is a leaf of an answer, or the rows of it over after and, if there are
// more, not over through.
type part struct {
	LeafVersions
	after, through []byte
}

const (
	askBranches = 16
	askLeaves   = 1024
	askKeys     = 512
)

func (c *Copy) startCompare(p *peer) error {
	p.again, p.stale, p.begun, p.tries = false, false, c.now, p.tries+1
	if sealed, err := c.sealAll(); err != nil || !sealed {
		p.stale = true
		return err
	}
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return err
	}
	if p.paused {
		p.paused = false
		p.breakStream()
		p.cursor, p.lostCursor = st.SealedThrough, c.created.end()
	}
	if !p.waiting() {
		p.progress = c.now
	}
	p.compare = &comparison{begun: c.now, seq: st.SealedThrough, lostEnd: c.created.end(), stream: p.stream, record: c.records}
	c.askRoot(p)
	return nil
}

func (c *Copy) askRoot(p *peer) {
	p.compare.request, p.compare.asked = c.id(), c.now
	c.send(p, AskRoot{Request: p.compare.request, Root: c.tree.root})
}

// answered reports whether an answer belongs to the open question.
func (c *Copy) answered(p *peer, request uint64) bool {
	if p.compare == nil || p.compare.request != request {
		return false
	}
	p.compare.request = 0
	p.progress = c.now
	return true
}

func (c *Copy) gotRoot(p *peer, m TellRoot) error {
	if !c.answered(p, m.Request) {
		return nil
	}
	cmp := p.compare
	cmp.doubted = cmp.doubted || !m.Whole || cmp.rooted && cmp.losses != m.Losses
	if cmp.rooted && cmp.moves != m.Moves {
		cmp.incomplete, p.stale = true, true // only this copy knows that it needs another one
	}
	cmp.rooted, cmp.losses, cmp.moves = true, m.Losses, m.Moves
	if sealed, err := c.sealAll(); err != nil {
		return err
	} else if !sealed {
		return c.giveUp(p)
	}
	if !cmp.rowsDone {
		if m.Branches != nil {
			for i, sum := range m.Branches {
				if sum != c.tree.branches[i] {
					cmp.branches = append(cmp.branches, uint8(i))
				}
			}
		}
		// Two empty or stale copies often compare with each other at the same
		// time. They start at the two ends, so each row travels once.
		if c.session > p.session {
			slices.Reverse(cmp.branches)
		}
		cmp.rowsDone = len(cmp.branches) == 0
		if !cmp.rowsDone {
			return nil
		}
	}
	// The lost records are last, so the claim at the end includes the record
	// of a row that was replaced since the begin.
	theirs := map[int64]Sum{}
	for _, d := range m.Days {
		theirs[d.Day] = d.Sum
	}
	from := max(c.keepFrom(), m.LostFrom)
	for _, d := range c.lost.list(from) {
		if theirs[d.Day] != d.Sum {
			cmp.days = append(cmp.days, d.Day)
		}
		delete(theirs, d.Day)
	}
	for _, d := range m.Days {
		if _, ok := theirs[d.Day]; ok && d.Day >= from {
			cmp.days = append(cmp.days, d.Day)
			delete(theirs, d.Day)
		}
	}
	return nil
}

func (c *Copy) gotLeaves(p *peer, m TellLeaves) error {
	if !c.answered(p, m.Request) {
		return nil
	}
	cmp := p.compare
	if len(m.Branches) == 0 || len(m.Branches) > len(cmp.branches) {
		return c.giveUp(p)
	}
	if sealed, err := c.sealAll(); err != nil {
		return err
	} else if !sealed {
		return c.giveUp(p)
	}
	if err := c.loadAll(cmp.branches[:len(m.Branches)]); err != nil {
		return err
	}
	for i, b := range m.Branches {
		if b.Branch != cmp.branches[i] {
			return c.giveUp(p)
		}
		for j, sum := range b.Leaves {
			leaf := uint16(b.Branch)<<8 | uint16(j)
			if sum != c.tree.leaf(leaf) {
				cmp.leaves = append(cmp.leaves, leaf)
			}
		}
	}
	cmp.branches = cmp.branches[len(m.Branches):]
	return nil
}

func (c *Copy) gotVersions(p *peer, m TellVersions) error {
	if !c.answered(p, m.Request) {
		return nil
	}
	cmp := p.compare
	if len(m.Leaves) == 0 || len(m.Leaves) > len(cmp.leaves) {
		return c.giveUp(p)
	}
	cmp.page = nil
	for i, l := range m.Leaves {
		if l.Leaf != cmp.leaves[0] {
			return c.giveUp(p)
		}
		read := part{LeafVersions: l, after: cmp.after}
		cmp.after = nil
		if l.More {
			if i < len(m.Leaves)-1 || len(l.Listed) == 0 {
				return c.giveUp(p)
			}
			read.through = l.Listed[len(l.Listed)-1].Key.Append(nil)
			if bytes.Compare(read.through, read.after) <= 0 {
				return c.giveUp(p)
			}
			cmp.after = read.through
		} else {
			cmp.leaves = cmp.leaves[1:]
		}
		cmp.page = append(cmp.page, read)
	}
	return nil
}

// giveUp ends a comparison with a peer that answers with nonsense. The next
// one starts after a while.
func (c *Copy) giveUp(p *peer) error {
	p.pause()
	return nil
}

// advance goes on with the comparison until it needs an answer.
func (c *Copy) advance(p *peer) error {
	for p.compare != nil {
		cmp := p.compare
		switch {
		case len(cmp.send) > 0 || len(cmp.sendLost) > 0:
			if !p.room() {
				return nil
			}
			if err := c.sendCompared(p); err != nil {
				return err
			}
		case cmp.request != 0:
			return nil
		case len(cmp.page) > 0 && len(cmp.want) < askKeys:
			l := cmp.page[0]
			cmp.page = cmp.page[1:]
			if err := c.compareLeaf(cmp, l); err != nil {
				return err
			}
		case len(cmp.want) > 0:
			cmp.request, cmp.asked = c.id(), c.now
			cmp.wanted = firstKeys(cmp.want, askKeys)
			c.send(p, AskRows{Request: cmp.request, Keys: cmp.want[:cmp.wanted]})
		case len(cmp.leaves) > 0:
			cmp.request, cmp.asked = c.id(), c.now
			c.send(p, AskVersions{Request: cmp.request, Leaves: cmp.leaves[:min(askLeaves, len(cmp.leaves))], After: cmp.after})
		case len(cmp.branches) > 0:
			cmp.request, cmp.asked = c.id(), c.now
			c.send(p, AskLeaves{Request: cmp.request, Branches: cmp.branches[:min(askBranches, len(cmp.branches))]})
		case !cmp.rowsDone && !cmp.sending(p):
			// The peer has merged every row by now. So its last answer says whether it found
			// damage at that, and it has the record of each edit that lost.
			cmp.rowsDone = true
			c.askRoot(p)
		case len(cmp.days) > 0:
			cmp.request, cmp.asked = c.id(), c.now
			c.send(p, AskLost{Request: cmp.request, Day: cmp.days[0], After: cmp.lostAt})
		case cmp.sending(p):
			return nil
		default:
			c.finishCompare(p)
			if p.again && (cmp.incomplete || cmp.unknown > 0) {
				p.again, p.stale = false, true // else a row that one of the two refuses starts it at once, for ever
			}
			if p.again {
				return c.startCompare(p)
			}
		}
	}
	return nil
}

// sending reports whether the peer still has to confirm rows of the comparison.
func (cmp *comparison) sending(p *peer) bool {
	return slices.ContainsFunc(p.chunks, func(ch chunk) bool { return ch.compare == cmp })
}

func (c *Copy) finishCompare(p *peer) {
	cmp := p.compare
	p.compare = nil
	if !cmp.incomplete {
		p.tries = 0
		p.confirmed = max(p.confirmed, cmp.seq)
		p.lostHeld = max(p.lostHeld, cmp.lostEnd)
		p.lacks.proved(cmp.seq, cmp.record)
		if cmp.stream == p.stream {
			p.based = p.stream
		}
		c.credit(p)
	}
	p.unknown = cmp.unknown
	c.out.Compared = append(c.out.Compared, Compared{Peer: p.name, Begun: cmp.begun, Complete: !cmp.incomplete && cmp.unknown == 0, Given: !cmp.incomplete, Whole: !cmp.doubted, Rows: cmp.rows, Unknown: cmp.unknown})
}

// compareLeaf finds which rows of a part of a leaf to send and to ask for.
func (c *Copy) compareLeaf(cmp *comparison, theirs part) error {
	mine := map[string]Listed{}
	sum := Sum{}
	if err := c.store.View(func(tx Tx) error {
		if err := c.load(tx, uint8(theirs.Leaf>>8), nil); err != nil {
			return err
		}
		return tx.Leaf(theirs.Leaf, func(l Listed) bool {
			mine[string(l.Key.Append(nil))] = l
			sum.xor(l.Sum)
			return true
		})
	}); err != nil {
		return err
	}
	if sum != c.tree.leaf(theirs.Leaf) {
		// Damage took a row out of the list, or its number of the leaf is another
		// one now, and nobody knows whether the peer has it. The scrub finds the
		// second. Of the first there can be nothing left to find, so make the
		// fingerprints again.
		cmp.incomplete = true
		if err := c.store.View(func(tx Tx) error { return c.reloadFor(tx, theirs.Leaf, sum) }); err != nil {
			return err
		}
	}
	for _, t := range theirs.Listed {
		key := string(t.Key.Append(nil))
		m, ok := mine[key]
		delete(mine, key)
		switch {
		case ok && m.Sealed && m.Sum == t.Sum:
			continue
		case ok && !m.Sealed || ok && m.Stamp == t.Stamp:
			// The order depends on what is not in the list.
			cmp.send = append(cmp.send, t.Key)
			cmp.want = append(cmp.want, t.Key)
		case ok && t.Stamp.before(m.Stamp):
			cmp.send = append(cmp.send, t.Key)
		default:
			cmp.want = append(cmp.want, t.Key)
		}
		cmp.rows++
	}
	var only []string
	for key := range mine {
		if key > string(theirs.after) && (!theirs.More || key <= string(theirs.through)) {
			only = append(only, key)
		}
	}
	slices.Sort(only)
	cmp.rows += len(only)
	for _, key := range only {
		cmp.send = append(cmp.send, mine[key].Key)
	}
	return nil
}

// sendCompared sends one chunk of the rows or the lost records that the
// comparison found.
func (c *Copy) sendCompared(p *peer) error {
	cmp := p.compare
	push := Push{Waited: len(c.waits) > 0}
	ch := chunk{compare: cmp}
	if err := c.store.View(func(tx Tx) error {
		for len(cmp.send) > 0 && len(push.Rows) < maxItems {
			row, ok, err := tx.Row(cmp.send[0])
			if err != nil {
				return err
			}
			if !ok {
				cmp.incomplete, p.stale = true, true // damage took it after the list
			} else if !c.add(&push, &ch, p, row) {
				return nil
			}
			cmp.send = cmp.send[1:]
		}
		if len(cmp.sendLost) == 0 {
			return nil
		}
		return c.addLost(tx, cmp, &push, &ch)
	}); err != nil {
		return err
	}
	cmp.incomplete = cmp.incomplete || ch.omitted
	if len(push.Rows) > 0 || len(push.Lost) > 0 {
		c.sendChunk(p, push, ch)
	}
	return nil
}

// addLost fills a push with records of cmp.sendDay, which cmp.sendLost names.
func (c *Copy) addLost(tx Tx, cmp *comparison, push *Push, ch *chunk) error {
	missing := map[Sum]bool{}
	for _, sum := range cmp.sendLost {
		missing[sum] = true
	}
	full := false
	if err := tx.Lost(cmp.sendDay, func(r LostRecord) bool {
		sum := r.Row.Sum()
		if !missing[sum] {
			return true
		}
		size := len(r.Row.Append(nil))
		if !ch.fits(size) || len(push.Lost) >= maxItems {
			full = true
			return false
		}
		delete(missing, sum)
		if size <= MaxRow {
			push.Lost = append(push.Lost, r)
			ch.bytes += size
		}
		return true
	}); err != nil {
		return err
	}
	if full {
		cmp.sendLost = slices.DeleteFunc(cmp.sendLost, func(s Sum) bool { return !missing[s] })
	} else {
		for sum := range missing {
			// The record is damaged here, so the peer cannot get it yet. One that
			// moved to another day is sent there.
			if c.lost.day[sum] == cmp.sendDay {
				cmp.incomplete = true
				c.unread = append(c.unread, sum)
			}
		}
		cmp.sendLost = nil
	}
	return nil
}

func (c *Copy) gotRows(p *peer, m TellRows) error {
	if !c.answered(p, m.Request) {
		return nil
	}
	cmp := p.compare
	if m.Answered == 0 || m.Answered > cmp.wanted || len(m.Rows) > m.Answered {
		return c.giveUp(p)
	}
	results, err := c.merge(p, m.Rows, nil)
	if err != nil {
		return err
	}
	if len(m.Rows) < m.Answered {
		cmp.incomplete = true
	}
	for i, r := range results {
		switch {
		case r != Refused:
		case m.Rows[i].Version.Possible():
			cmp.unknown++
		default:
			cmp.incomplete = true
		}
	}
	cmp.want = cmp.want[m.Answered:]
	return c.store.View(func(tx Tx) error { return c.sendGreater(tx, cmp, m.Rows, results) })
}

// sendGreater finds the rows that lost here after all. The version of the
// peer was the greater one when this copy asked for it, and then a third node
// brought a greater one still. The peer needs that one now. It also needs the
// one in the place of a row that this copy could not take: nobody knows here
// whether the row of the peer saw it, and the peer then finds out.
func (c *Copy) sendGreater(tx Tx, cmp *comparison, theirs []Row, results []Result) error {
	for i, r := range theirs {
		mine, ok, err := tx.Row(r.Key)
		if err != nil {
			return err
		}
		if ok && (results[i] == Refused || mine.Version.Stamp != r.Version.Stamp) {
			cmp.send = append(cmp.send, r.Key)
		}
	}
	return nil
}

func (c *Copy) gotLost(p *peer, m TellLost) error {
	if !c.answered(p, m.Request) {
		return nil
	}
	cmp := p.compare
	if len(cmp.days) == 0 || m.Day != cmp.days[0] || m.After != cmp.lostAt || m.More && len(m.Records) == 0 {
		return c.giveUp(p)
	}
	last := cmp.lostAt
	theirs := map[Sum]bool{}
	for _, r := range m.Records {
		sum := r.Row.Sum()
		if compareSums(sum, last) <= 0 || r.Day != m.Day {
			return c.giveUp(p)
		}
		last = sum
		theirs[sum] = true
	}
	for _, sum := range c.lost.of(m.Day) {
		if compareSums(sum, cmp.lostAt) > 0 && (!m.More || compareSums(sum, last) <= 0) && !theirs[sum] {
			cmp.sendLost = append(cmp.sendLost, sum)
		}
	}
	cmp.sendDay = m.Day
	cmp.lostAt = last
	if !m.More {
		cmp.days, cmp.lostAt = cmp.days[1:], Sum{}
	}
	_, err := c.merge(p, nil, m.Records)
	return err
}

// firstKeys is how many of the keys go into one question.
func firstKeys(keys []Key, most int) int {
	ch := chunk{}
	for i, k := range keys {
		size := len(k.Append(nil))
		if i == most || !ch.fits(size) {
			return i
		}
		ch.bytes += size
	}
	return len(keys)
}
