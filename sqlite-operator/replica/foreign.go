package replica

import "slices"

// foreign is what a peer might not have of the rows and the lost records that
// other nodes wrote. A push does not have them, so no receipt says anything
// about them. Only a finished comparison proves that the peer has what was here
// when it began.
type foreign struct {
	// rows has, for each site, the counter of the last row here that the peer
	// might not have. The site anySite stands for every row through its counter.
	rows map[int64]int64
	// record is the number of the last such lost record, or zero.
	record int
	// through is the counter through which a comparison proved every row.
	through int64
}

const (
	// anySite is no site, because every site is positive.
	anySite = 0
	// maxForeign bounds the sites of one peer. A site ends with each boot of a
	// node, so a copy that is filled again can meet many old ones.
	maxForeign = 256
	// announceAfter is how long the contents of a durable copy stay the same
	// before it tells the peers. While nodes write all the time, that would prove
	// nothing for long.
	announceAfter = 2_000
	// quietAfter is how long no row and no record of another node comes before
	// this copy compares with the peers that might not have the last ones. The
	// seal, and then the announcement of each peer, come before.
	quietAfter = sealAfter + 2*announceAfter
	// dueAfter is the longest wait for that quiet time when SafeToEvict needs a
	// comparison, because the author of a row is not linked. A node that starts again
	// leaves such rows, because it has another site.
	dueAfter = 30_000
)

// unproved is the state of a peer before its first comparison.
func (c *Copy) unproved() foreign {
	return foreign{rows: map[int64]int64{anySite: c.foreignSeq}, record: c.records}
}

func (f *foreign) none() bool { return len(f.rows) == 0 && f.record == 0 }

func (f *foreign) row(site, seq int64) {
	if len(f.rows) >= maxForeign {
		clear(f.rows)
		site = anySite
	}
	f.rows[site] = seq
}

// hasRows reports whether the peer has every row of another node through a counter.
func (f *foreign) hasRows(through int64) bool { return f.through >= through || len(f.rows) == 0 }

// proved is the end of a comparison that began at the counter seq, after the
// lost record with the number record.
func (f *foreign) proved(seq int64, record int) {
	f.through = max(f.through, seq)
	for site, last := range f.rows {
		if last <= seq {
			delete(f.rows, site)
		}
	}
	if f.record <= record {
		f.record = 0
	}
}

// foreignRow notes that a row of a site came from a peer, so the others might
// not have it.
func (c *Copy) foreignRow(from *peer, site, seq int64) {
	for _, p := range c.peers {
		if p != from {
			p.lacks.row(site, seq)
		}
	}
	c.foreignSeq = seq
	c.quietAt = c.now + quietAfter
	if c.dueAt == 0 && c.author(site) == nil {
		c.dueAt = c.now + dueAfter
	}
}

// foreignRecord is the same for a lost record. From is nil for one that this
// copy made.
func (c *Copy) foreignRecord(from *peer) {
	c.records++
	for _, p := range c.peers {
		if p != from {
			p.lacks.record = c.records
		}
	}
	c.quietAt = c.now + quietAfter
}

// announce tells every peer what this copy has, after one sync for all of them.
// The peers need it to know when their own disks can go, so none of them has to
// ask, and only a durable copy counts.
func (c *Copy) announce() {
	if c.announceAt == 0 || c.now < c.announceAt {
		return
	}
	c.announceAt = 0
	if !c.config.Durable || len(c.suspects) > 0 {
		return
	}
	for _, p := range c.peers {
		if p.connected {
			c.send(p, c.contents)
		}
	}
}

// announced takes the announcement of a peer as the proof of a comparison. One
// from an earlier life of the peer proves nothing.
func (c *Copy) announced(p *peer, m Message, a Announce) error {
	if !p.connected || !p.pinned || p.session != m.Session {
		return nil
	}
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return err
	}
	rows, record := int64(0), 0
	if a.Root == c.tree.root {
		rows = st.SealedThrough // the tree does not have the later ones
	}
	if a.Lost == c.lost.all() {
		record = c.records
	}
	p.lacks.proved(rows, record)
	return nil
}

// compareQuiet starts the comparisons that prove what the durable peers have,
// after no row of another node came for a while, or when they are due.
func (c *Copy) compareQuiet() error {
	if c.quietAt != 0 && c.now >= c.quietAt {
		c.quietAt, c.dueAt = 0, 0
		return c.compareLacking(func(p *peer) bool { return !p.lacks.none() })
	}
	if c.dueAt != 0 && c.now >= c.dueAt {
		c.dueAt = 0
		return c.compareLacking(func(p *peer) bool {
			for site := range p.lacks.rows {
				if c.author(site) == nil {
					return true
				}
			}
			return false
		})
	}
	return nil
}

// compareLacking starts a comparison with each durable peer for which lacks is
// true. One that is under way began too early, and another follows it.
func (c *Copy) compareLacking(lacks func(*peer) bool) error {
	for _, p := range c.peers {
		if !p.durable || !p.connected || !lacks(p) {
			continue
		}
		if p.compare != nil {
			p.again = true
			continue
		}
		if err := c.startCompare(p); err != nil {
			return err
		}
	}
	return nil
}

// author is the peer that is linked and says that it writes with the site now.
// A site that a node had earlier has none, because the node could have lost its
// disk since. When two nodes say that they have one site, nobody knows which one
// has which row, so it has none either.
func (c *Copy) author(site int64) *peer {
	if site == anySite || c.own[site] {
		return nil
	}
	var author *peer
	for _, p := range c.peers {
		if p.connected && p.pinned && p.siteOf == p.session && p.site == site {
			if author != nil {
				return nil
			}
			author = p
		}
	}
	return author
}

// hear notes the site in a message of a peer. A message of an earlier life of
// the peer says nothing about this one, and neither does one that others overtook.
// Everything else in a message needs no such rule: see "Messages that arrive late"
// in the design.
func (c *Copy) hear(p *peer, m Message) error {
	if p.pinned && m.Session != p.session || p.siteOf == m.Session && m.Number < p.heard {
		return nil
	}
	old := p.site
	p.site, p.siteOf, p.heard = m.Site, m.Session, m.Number
	if old == m.Site {
		return nil
	}
	return c.authorGone(old)
}

// authorGone starts the comparisons for the rows of a site that nobody has any
// more. While its author was linked, SafeToEvict did not need them.
func (c *Copy) authorGone(site int64) error {
	if site == anySite {
		return nil
	}
	return c.compareLacking(func(p *peer) bool { _, ok := p.lacks.rows[site]; return ok })
}

// has reports whether a durable peer has every local edit, also one that lost, and so
// much of what other nodes wrote. It has to be linked: one that is away could have lost
// its disk.
func (c *Copy) has(p *peer, st State, foreign func(*foreign) bool) bool {
	return p.durable && p.connected && p.pinned && p.confirmed >= st.Seq && p.lostHeld >= c.created.end() && foreign(&p.lacks)
}

// heldElsewhere reports whether Config.Copies durable peers have everything, as
// has says, and nothing here is damaged.
func (c *Copy) heldElsewhere(foreign func(*foreign) bool) (Contents, bool, error) {
	return c.heldBy(func(string) bool { return true }, foreign)
}

func (c *Copy) heldBy(counts func(peer string) bool, foreign func(*foreign) bool) (Contents, bool, error) {
	if len(c.suspects) > 0 {
		return Contents{}, false, nil
	}
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return Contents{}, false, err
	}
	holders := slices.DeleteFunc(slices.Clone(c.peers), func(p *peer) bool { return !counts(p.name) || !c.has(p, st, foreign) })
	return Contents{st.Site, st.Seq, c.tree.root, c.lost.all()}, len(holders) >= c.config.Copies, nil
}
