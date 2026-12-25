package replica

import (
	"cmp"
	"maps"
	"slices"
)

// Whatever another node has of this copy got its checksum here first. Without that,
// damage to the row in the time before the seal would go unnoticed. This copy would
// compute the checksum of the damaged contents, and send them as the version that the
// other node has, so two different versions would have one stamp.

// maxUnsealed is the greatest length of Output.Unsealed.
const maxUnsealed = 4096

// Unsealed is the checksum of an edit that left the node before the store had it. The
// entry with no Sum says that every edit up to Seq had its checksum in the store. When
// one of them has none, the file is an older one, or its disk lied.
type Unsealed struct {
	Site int64 // of the copy, because the numbers of another file name other edits
	Seq  int64
	Sum  Sum
}

// remember takes the list that the agent kept from its last life. After a boot, the
// store gave the file another site before this, so each earlier site of the file counts.
func (c *Copy) remember(tx Tx, list []Unsealed) error {
	c.unsealed, c.kept = map[int64]Unsealed{}, c.config.UnsealedLost
	for _, l := range list {
		own, err := tx.Own(l.Site)
		if err != nil {
			return err
		}
		all := l.Sum == Sum{}
		c.kept = c.kept || !all
		switch {
		case !own:
		case all:
			c.sealed = l
		default:
			c.unsealed[l.Seq], c.lastListed = l, max(c.lastListed, l.Seq)
		}
	}
	return nil
}

// listed finds a row on the list.
func (c *Copy) listed(ch Change) (Sum, bool) {
	l, ok := c.unsealed[ch.Seq]
	if !ok || ch.Sealed || c.before(l, ch) {
		return Sum{}, false
	}
	return l.Sum, true
}

// before reports whether an entry is from before a row. An older file that came with a
// boot counts on from a lower number, so an edit of the present site can have the number
// of an earlier one.
func (c *Copy) before(l Unsealed, ch Change) bool {
	return l.Site != c.site && ch.Version.Site == c.site
}

// unchecked reports whether a row had a checksum that is gone.
func (c *Copy) unchecked(ch Change) bool {
	return !ch.Sealed && (c.config.UnsealedLost || ch.Seq <= c.sealed.Seq && !c.before(c.sealed, ch))
}

// sealLeaving stores the checksums of the rows in the messages of this event. A
// program can keep the write lock for a long time, and nobody has to wait for that. The
// rows then leave, and their checksums go into Output.Unsealed.
func (c *Copy) sealLeaving() error {
	rows := slices.CompactFunc(slices.SortedStableFunc(slices.Values(c.leaving), func(a, b Change) int {
		return cmp.Compare(a.Seq, b.Seq)
	}), func(a, b Change) bool { return a.Seq == b.Seq }) // a row leaves to each peer
	c.leaving = nil
	if len(rows) == 0 {
		return nil
	}
	seal := func(u *update) error {
		for _, sent := range rows {
			if err := c.sealAs(u, sent.Key, sent.Seq, sent.Row.Sum()); err != nil {
				return err
			}
		}
		return nil
	}
	if len(c.unsealed)+len(rows) > maxUnsealed {
		return c.update(seal)
	}
	if sealed, err := c.updateWith(c.store.TryUpdate, seal); sealed || err != nil {
		return err
	}
	for _, sent := range rows {
		c.unsealed[sent.Seq] = Unsealed{c.site, sent.Seq, sent.Row.Sum()}
		c.lastListed = max(c.lastListed, sent.Seq)
	}
	c.kept = true
	list := make([]Unsealed, 0, len(c.unsealed)+1)
	if c.sealed.Seq > 0 {
		list = append(list, c.sealed)
	}
	for _, seq := range slices.Sorted(maps.Keys(c.unsealed)) {
		list = append(list, c.unsealed[seq])
	}
	c.out.Unsealed = &list
	return nil
}

// sealAs stores the checksum that an edit left with, also when the contents are other
// ones by now. The next check of the row then finds the damage. A later edit of the
// row leaves in another event.
func (c *Copy) sealAs(u *update, key Key, seq int64, sum Sum) error {
	ch, ok, err := u.tx.Row(key)
	if err != nil || !ok || ch.Seq != seq || ch.Sealed {
		return err
	}
	return c.seal(u, ch, sum)
}

// sealRemembered is the first thing in every write, so no other code meets a row
// whose checksum is only on the list.
func (c *Copy) sealRemembered(u *update) error {
	if len(c.unsealed) == 0 {
		return nil
	}
	seqs := slices.Sorted(maps.Keys(c.unsealed))
	last := seqs[len(seqs)-1]
	var rows []Change
	if err := u.tx.Changes(seqs[0]-1, func(ch Change) bool {
		if _, ok := c.listed(ch); ok {
			rows = append(rows, ch)
		}
		return ch.Seq < last
	}); err != nil {
		return err
	}
	for _, ch := range rows {
		sum, _ := c.listed(ch)
		if err := c.seal(u, ch, sum); err != nil {
			return err
		}
	}
	u.then(func() { clear(c.unsealed) })
	return nil
}

// dropList empties the list of the agent, after a sync that covers the checksums in
// the store. The seals are past the last entry by then, so the list can say how far
// they were.
func (c *Copy) dropList() error {
	if !c.kept || len(c.unsealed) > 0 {
		return nil
	}
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return err
	}
	if st.SealedThrough < min(c.lastListed, st.Seq) { // an older file has a lower Seq
		return nil
	}
	if err := c.store.Sync(); err != nil {
		return err
	}
	c.kept, c.lastListed, c.sealed = false, 0, Unsealed{Site: c.site, Seq: st.SealedThrough}
	c.out.Unsealed = &[]Unsealed{c.sealed}
	return nil
}

// start seals what the last life left on the list.
func (c *Copy) start() error {
	if c.started {
		return nil
	}
	if len(c.unsealed) > 0 {
		if err := c.update(func(*update) error { return nil }); err != nil {
			return err
		}
	}
	if err := c.sealUnchecked(); err != nil {
		return err
	}
	c.started = true
	return nil
}

// sealUnchecked seals the rows as they are whose checksums are gone, and tells it. It
// must not make them doubtful: a doubtful version loses to every whole one, also to an
// older one, and the messages with these edits can be lost too.
func (c *Copy) sealUnchecked() error {
	count := map[string]int{}
	if err := c.store.View(func(tx Tx) error {
		st, err := c.state(tx)
		if err != nil {
			return err
		}
		return tx.Changes(st.SealedThrough, func(ch Change) bool {
			if c.unchecked(ch) {
				count[ch.Key.Table]++
			}
			return true
		})
	}); err != nil {
		return err
	}
	if len(count) == 0 {
		if c.config.UnsealedLost {
			c.out.Alerts = append(c.out.Alerts, Alert{Kind: AlertUnchecked})
		}
		return nil
	}
	for _, table := range slices.Sorted(maps.Keys(count)) {
		c.out.Alerts = append(c.out.Alerts, Alert{Kind: AlertUnchecked, Key: Key{Table: table}, Count: count[table]})
	}
	_, err := c.sealAll()
	return err
}
