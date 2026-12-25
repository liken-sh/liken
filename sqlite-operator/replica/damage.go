package replica

import (
	"maps"
	"slices"
)

// Scrub checks the next rows, about as many as given, in the order of their
// counters. Then it looks for rows with no version, and checks the lost records,
// as many at a time. After the last record it starts again. It reports whether
// it did.
func (c *Copy) Scrub(now int64, rows int) (Output, bool, error) {
	whole := false
	out, err := c.event(now, func() (err error) {
		if !c.strays {
			if c.strays, err = c.scrubVersions(rows); err != nil || !c.strays {
				return err
			}
			c.leftForStrays = false
		}
		if !c.mending {
			if c.mending, err = c.stampStrays(rows); err != nil || !c.mending {
				return err
			}
		}
		if c.mended, whole, err = c.mendLost(c.mended, rows); err != nil || !whole {
			return err
		}
		c.strays, c.strayed, c.mending, c.mended = false, Key{}, false, nil
		// The versions have no trace of a row that is gone. The fingerprints do.
		return c.store.View(func(tx Tx) error { return c.reload(tx, nil) })
	})
	return out, whole, err
}

// scrubVersions checks the next rows that have a version, and reports whether
// it reached the last one.
func (c *Copy) scrubVersions(rows int) (bool, error) {
	whole := true
	unsealed := int64(0)
	if err := c.store.View(func(tx Tx) error {
		st, err := c.state(tx)
		if err != nil {
			return err
		}
		read, last := 0, int64(0)
		err = tx.Changes(c.scrubbed, func(ch Change) bool {
			if read == rows {
				whole = false
				return false
			}
			read++
			last = ch.Seq
			if ch.broken() || ch.misplaced() {
				c.suspects = append(c.suspects, ch.Key)
			}
			if !ch.Sealed && ch.Seq <= st.SealedThrough && unsealed == 0 {
				unsealed = ch.Seq
			}
			return true
		})
		c.scrubbed = last
		if whole {
			c.scrubbed = 0
		}
		return err
	}); err != nil || unsealed == 0 {
		return whole, err
	}
	// The mark of the row or SealedThrough was damaged. No seal would look at
	// the row again.
	return whole, c.update(func(u *update) error {
		st, err := c.state(u.tx)
		if err != nil {
			return err
		}
		st.SealedThrough = min(st.SealedThrough, unsealed-1)
		return u.tx.SetState(st)
	})
}

// stampStrays gives a version to the rows of a page that have none, and reports
// whether the page was the last one. Nobody knows where such a row came from,
// so it becomes a doubtful version of this copy.
func (c *Copy) stampStrays(rows int) (bool, error) {
	after, found := c.strayed, false
	whole := false
	if err := c.store.View(func(tx Tx) (err error) {
		c.strayed, whole, err = tx.Strays(after, rows, func(Row) bool { found = true; return false })
		return err
	}); err != nil || !found {
		return whole, err
	}
	err := c.update(func(u *update) error {
		// A program could have written since, so read the page again.
		var strays []Row
		var err error
		if c.strayed, whole, err = u.tx.Strays(after, rows, func(r Row) bool {
			strays = append(strays, r)
			return true
		}); err != nil {
			return err
		}
		counts := map[string]int{}
		for _, r := range strays {
			counts[r.Key.Table]++
			if !u.tx.Knows(r) {
				continue // a null in the key, for example: no copy could store it
			}
			// The disk can have lost the version of an edit that a program waits for.
			if err := c.distrustStrays(u); err != nil {
				return err
			}
			st, err := c.state(u.tx)
			if err != nil {
				return err
			}
			if err := c.putDoubtful(u, r, st); err != nil {
				return err
			}
		}
		for _, table := range slices.Sorted(maps.Keys(counts)) {
			c.alert(AlertStray, "", Key{Table: table}, Stamp{Site: c.seen.Site})
			c.out.Alerts[len(c.out.Alerts)-1].Count = counts[table]
		}
		return nil
	})
	return whole, err
}

// distrustStrays is distrust for the rows with no version, with one new site for
// each pass of the scrub. A program can write a million of them with the triggers
// disabled, and each new site ends every wait. A row that loses its version after
// that, and in the same pass, can be an edit under the new site, and nobody is told
// of it. A merge that finds one between two passes always takes a new site.
func (c *Copy) distrustStrays(u *update) error {
	passing := c.strays && !c.mending
	if passing && c.leftForStrays {
		return c.notWhole(u)
	}
	if passing {
		u.then(func() { c.leftForStrays = true })
	}
	return c.distrust(u)
}

// repair looks at each suspect again. A damaged row becomes a doubtful version, and
// a comparison brings the true one from any peer that has it. When the two meet on
// another node later, that node compares.
func (c *Copy) repair() error {
	if err := c.mendUnread(); err != nil {
		return err
	}
	if c.reindex {
		if err := c.update((*update).repairIndex); err != nil {
			return err
		}
		c.reindex = false
	}
	suspects := c.suspects
	c.suspects = nil
	if len(suspects) > 0 {
		if err := c.update(func(u *update) error {
			for _, key := range suspects {
				if err := c.mend(u, key); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if !c.doubted {
		return nil
	}
	c.doubted = false
	for _, p := range c.peers {
		switch {
		case !p.connected:
			// The comparison of the next link finds it.
		case p.compare != nil:
			p.again = true
		default:
			if err := c.startCompare(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// mend repairs a row if it is still damaged.
func (c *Copy) mend(u *update, key Key) error {
	ch, ok, err := u.tx.Row(key)
	switch {
	case err != nil || !ok:
		return err
	case ch.broken():
		return c.doubt(u, ch, "")
	case ch.misplaced():
		// The key says where the checksum belongs, so no peer has to help.
		c.alert(AlertDamaged, "", key, ch.Version.Stamp)
		u.touchOld(ch)
		u.touch(key)
		return u.tx.Seal(key, ch.Seq, ch.Sum)
	}
	return nil
}

// doubt puts a doubtful version in the place of a damaged one. Any part of the
// damaged one can be wrong, its time and its history too.
func (c *Copy) doubt(u *update, ch Change, peer string) error {
	c.alert(AlertDoubtful, peer, ch.Key, ch.Version.Stamp)
	u.touchOld(ch)
	if err := c.distrust(u); err != nil {
		return err
	}
	st, err := c.state(u.tx)
	if err != nil {
		return err
	}
	return c.putDoubtful(u, ch.Row, st)
}

// putDoubtful stores contents that can be wrong, as the next version of this copy.
func (c *Copy) putDoubtful(u *update, r Row, st State) error {
	u.touch(r.Key)
	u.then(func() { c.doubted, c.recount = true, true })
	return u.tx.Put(Row{Key: r.Key, Version: doubtful(r.Version, c.now, st.Site, st.Seq+1)})
}

// movedLeaf runs when a row goes to another leaf. A comparison that is under way
// could have passed that leaf before, also one of a peer, which finds that in TellRoot.
func (c *Copy) movedLeaf() {
	c.moves++
	for _, p := range c.peers {
		if p.compare != nil {
			p.compare.incomplete, p.stale = true, true
		}
	}
}

// distrustCompares runs when damage took something away that the comparisons
// under way count on. Each peer gets another one.
func (c *Copy) distrustCompares() {
	c.moves++
	for _, p := range c.peers {
		p.stale = true
		if p.compare != nil {
			p.compare.incomplete = true
		}
	}
}

// Doubtful is how many rows of each table are doubtful. It is right after each
// event, and a program can write such a row since. The caller does not change it.
func (c *Copy) Doubtful() map[string]int64 { return c.doubtful }

// countDoubtful counts again when an event or a program can have changed the
// number. Without a doubtful row, no edit of a program can.
func (c *Copy) countDoubtful() error {
	if !c.recount {
		return nil
	}
	return c.store.View(func(tx Tx) (err error) {
		if c.doubtful, err = tx.Doubtful(); err == nil {
			c.recount = false
		}
		return err
	})
}
