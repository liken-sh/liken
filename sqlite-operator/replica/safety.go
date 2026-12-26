package replica

import "iter"

// Unsent describes the local edits that no peer has confirmed.
type Unsent struct {
	Count int
	// Oldest is the time of the oldest one in milliseconds since the Unix
	// epoch, or zero.
	Oldest int64
}

// Unsent reads the rows since State.HeldThrough. An edit that lost before it
// reached a peer counts too, while its record is only here.
func (c *Copy) Unsent() (Unsent, error) {
	var u Unsent
	count := func(at int64) {
		at = max(at, -at) // a doubtful version has the time of the repair, counted down
		u.Count++
		if u.Oldest == 0 || at < u.Oldest {
			u.Oldest = at
		}
	}
	held := 0
	for _, p := range c.peers {
		held = max(held, p.lostHeld)
	}
	records, _ := c.created.after(max(held, c.created.first))
	for _, r := range records {
		count(r.Row.Version.At)
	}
	u.Count += max(0, c.created.first-held) // the list dropped these
	err := c.store.View(func(tx Tx) error {
		return tx.Changes(c.held, func(ch Change) bool {
			if ch.Local {
				count(ch.Version.At)
			}
			return true
		})
	})
	return u, err
}

// SafeToRemove reports whether the disk of this copy can go. Config.Copies
// durable peers then have everything that this copy has: its own edits, and the
// rows and the lost records of other nodes. No row is damaged. A row of another
// node makes it false until a comparison shows that the peers have the row. The
// comparison starts when no such row came for a moment. A peer counts while its
// link is up: one that is away could have lost its disk.
//
// Mounted is whether a pod has the copy. Its next write could make the answer
// wrong before a person reads it.
func (c *Copy) SafeToRemove(mounted bool) (bool, error) {
	if mounted {
		return false, nil
	}
	_, held, err := c.HeldElsewhere()
	return held, err
}

// HeldBy is HeldElsewhere, and counts only the peers for which counts is true. A link
// can look up after its peer lost the power, and the caller can know who answered.
func (c *Copy) HeldBy(counts func(peer string) bool) (bool, error) {
	_, held, err := c.heldBy(counts, (*foreign).none)
	return held, err
}

// Contents names what a copy has at a moment. Each local edit and each row of
// a peer raises Seq. A record of a loss does not, so Lost is there too. Rows counts a
// local edit only after its seal, about a second later. A file whose last edits are
// not sealed yet has other Rows than SumOf gives, so it never matches by mistake.
type Contents struct {
	Site, Seq int64
	Rows      Sum // of the rows with a version, the deleted ones too
	Lost      Sum // of the lost records
}

// SumOf is Contents.Rows of a file with the checksums of these rows, or
// Contents.Lost of one with the checksums of these lost records. Each is the one
// that Row computes from what was read, and not the stored one, because damage can
// leave that whole. Each is there once. A marker does not count.
func SumOf(sums iter.Seq[Sum]) (all Sum) {
	for sum := range sums {
		all.xor(sum)
	}
	return all
}

// HeldElsewhere is SafeToRemove without a look at the pods, and names what the
// durable peers have. When the file is damaged later and what can be read of it
// still has these values, and no row without a version, then it has nothing that
// only this copy had.
func (c *Copy) HeldElsewhere() (Contents, bool, error) {
	return c.heldElsewhere((*foreign).none)
}

// Contents is as of the last event.
func (c *Copy) Contents() Contents {
	return Contents{Site: c.seen.Site, Seq: c.seen.Seq, Rows: c.tree.root, Lost: c.lost.all()}
}

// SafeToEvict reports whether this copy can be away for a while, and its disk
// stays. It is SafeToRemove without two things, so nodes that write all the time do not
// make it false. A row whose author is linked to this copy now is on the disk of the
// author, which sends it to the durable copies itself. A lost record of what another node
// wrote is about an edit that already lost to a later one.
func (c *Copy) SafeToEvict() (bool, error) {
	_, held, err := c.heldElsewhere(func(f *foreign) bool {
		for site := range f.rows {
			if c.author(site) == nil {
				return false
			}
		}
		return true
	})
	return held, err
}

// Unknown is about how many rows of other nodes wait for a schema that has
// their table and their columns: the most that one peer has.
func (c *Copy) Unknown() int {
	most := 0
	for _, p := range c.peers {
		most = max(most, p.unknown)
	}
	return most
}
