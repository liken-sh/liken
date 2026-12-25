package replica

import "cmp"

// scans bounds how many rows of other nodes one event passes over.
const scans = 4

// push sends the peer what is new since the last push, as far as the window
// allows. With hurry it sends a message even if nothing is new, because a
// program waits.
func (c *Copy) push(p *peer, hurry bool) error {
	for range scans {
		if !p.connected || p.paused || !p.room() {
			return nil
		}
		push := Push{Waited: hurry || len(c.waits) > 0}
		ch := chunk{stream: p.stream}
		if err := c.store.View(func(tx Tx) error { return c.readNew(tx, p, &push, &ch) }); err != nil {
			return err
		}
		if hurry || len(push.Rows) > 0 || len(push.Lost) > 0 {
			c.sendChunk(p, push, ch)
		} else {
			c.extend(p, ch)
		}
		if hurry || ch.last {
			return nil
		}
	}
	c.more = true
	return nil
}

// readNew fills one push from the cursors of the peer.
func (c *Copy) readNew(tx Tx, p *peer, push *Push, ch *chunk) error {
	st, err := c.state(tx)
	if err != nil {
		return err
	}
	if st.Site != c.site {
		return nil // the rows of a wrong site would look like those of a peer
	}
	records, ok := c.created.after(p.lostCursor)
	if !ok {
		p.pause()
		return nil
	}
	// The records go first. A local edit that lost here is in no row, so the
	// counter must not pass it before the peer has its record.
	for _, r := range records {
		size := len(r.Row.Append(nil))
		if !ch.fits(size) {
			return nil
		}
		if size <= MaxRow {
			push.Lost = append(push.Lost, r)
			ch.bytes += size
		}
		p.lostCursor++
	}
	var failed error
	early := false
	read := 0
	if err := tx.Changes(p.cursor, func(row Change) bool {
		wanted := row.Local
		if !wanted {
			wanted, failed = c.replacedUnsent(tx, row.Version, p.confirmed)
		}
		if failed != nil {
			return false
		}
		if read == maxItems || wanted && !c.add(push, ch, p, row) {
			early = true
			return false
		}
		read++
		p.cursor = row.Seq
		return true
	}); err != nil || failed != nil {
		return cmp.Or(err, failed)
	}
	if !early {
		p.cursor = st.Seq
		if !ch.omitted {
			push.Through, ch.wire = st.Seq, st.Seq
		}
		ch.last, ch.upto, ch.lostTo = true, st.Seq, p.lostCursor
	}
	return nil
}

// replacedUnsent reports whether a version of another node was written on top
// of an edit of this one that the peer has not confirmed. The peer needs that
// version instead of the edit.
func (c *Copy) replacedUnsent(tx Tx, v Version, confirmed int64) (bool, error) {
	for _, r := range v.Past {
		if r.Through <= confirmed {
			continue
		}
		if own, err := c.isOwn(tx, r.Site); own || err != nil {
			return own, err
		}
	}
	return false, nil
}

// leastConfirmed is the counter through which every peer has the local edits.
func (c *Copy) leastConfirmed() int64 {
	least := c.seen.Seq
	for _, p := range c.peers {
		least = min(least, p.confirmed)
	}
	return least
}

// add puts a row into a push, and reports false when the push is full. A row
// that cannot leave the node is left out.
func (c *Copy) add(push *Push, ch *chunk, p *peer, row Change) bool {
	encoded := row.Append(nil)
	if sum, ok := c.listed(row); ok {
		row.Sealed, row.Sum = true, sum // on the list already
	}
	switch {
	case row.Sealed && sumOf(encoded) != row.Sum, !row.Version.Possible(), row.Version.Doubtful() && !row.Sealed:
		c.suspects = append(c.suspects, row.Key)
	case len(encoded) > MaxRow:
		c.alert(AlertTooLarge, "", row.Key, row.Version.Stamp)
	case !ch.fits(len(encoded)):
		return false
	default:
		if !row.Sealed {
			c.leaving = append(c.leaving, row)
		}
		push.Rows = append(push.Rows, row.Row)
		ch.rows = append(ch.rows, named{row.Key, c.goneWith(row.Key, row.Version, nil, c.seen.Seq)})
		ch.bytes += len(encoded)
		return true
	}
	ch.omitted = true
	if ch.stream != 0 {
		p.breakStream()
		ch.stream = 0
	}
	return true
}

func (c *Copy) sendChunk(p *peer, push Push, ch chunk) {
	if !p.waiting() {
		p.progress = c.now
	}
	ch.id, ch.sent = c.id(), c.now
	push.Chunk = ch.id
	p.chunks = append(p.chunks, ch)
	c.send(p, push)
	c.out.Sends[len(c.out.Sends)-1].Bulk = ch.compare != nil
}

// extend moves the credit over rows that the peer does not need, without a
// message. The receipt of the last chunk covers them.
func (c *Copy) extend(p *peer, ch chunk) {
	if !ch.last || ch.stream != p.stream {
		return
	}
	for i := len(p.chunks) - 1; i >= 0; i-- {
		if p.chunks[i].stream == p.stream {
			p.chunks[i].last, p.chunks[i].upto, p.chunks[i].lostTo = true, ch.upto, ch.lostTo
			return
		}
	}
	p.through, p.streamLost = ch.upto, ch.lostTo
	c.credit(p)
}

func (c *Copy) receivePush(p *peer, m Message, push Push) error {
	results, err := c.merge(p, push.Rows, push.Lost)
	if err != nil {
		return err
	}
	c.reply(p, m, Receipt{Chunk: push.Chunk, Through: push.Through, Results: results})
	return nil
}

// lostBefore runs when the receipt of a push came. Pushes and their receipts keep their
// order, but for the pushes of a comparison. So each one before it that has no receipt is
// lost, or its receipt is, and no wait may count on it.
func (p *peer) lostBefore(id uint64) {
	for i := range p.chunks {
		if ch := &p.chunks[i]; ch.id < id && !ch.acked && ch.compare == nil {
			ch.lost = true
		}
	}
	if p.extra != nil && p.extra.id < id {
		p.extra = nil
	}
}

func (c *Copy) receipt(p *peer, m Receipt) {
	c.extraReceipt(p, m)
	for i := range p.chunks {
		ch := &p.chunks[i]
		if ch.id != m.Chunk || ch.acked || len(m.Results) != len(ch.rows) || m.Through != ch.wire {
			continue
		}
		ch.acked = true
		p.progress = c.now
		if ch.compare == nil {
			p.lostBefore(ch.id)
		}
		for j, r := range m.Results {
			switch r {
			case Lost:
				c.lostAtPeer(ch.rows[j].gone...)
			case Refused:
				ch.refused = true
			}
		}
	}
	// A chunk gives credit only after every chunk before it.
	for len(p.chunks) > 0 && p.chunks[0].acked {
		ch := p.chunks[0]
		p.chunks = p.chunks[1:]
		switch {
		case ch.compare != nil:
			ch.compare.incomplete = ch.compare.incomplete || ch.refused
		case ch.stream != p.stream:
		case ch.refused:
			p.breakStream()
		case ch.last:
			p.through, p.streamLost = ch.upto, ch.lostTo
			c.credit(p)
		}
	}
}
