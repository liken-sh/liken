package replica

import "slices"

// tree is the fingerprints of a copy: 256 branches of 256 leaves. It always
// equals the tree that Sums would build, except for a stored checksum that
// was damaged since. After Rest, load brings a branch back before its leaves
// are read or changed.
type tree struct {
	root     Sum
	branches [256]Sum
	// leaves are made when a row needs them, so an empty copy is small. A
	// branch with a fingerprint and no leaves is not loaded.
	leaves [256]*[256]Sum
	// digests has the digest of the leaves of each branch that Rest dropped.
	digests [256]uint64
}

func (s *Sum) xor(o Sum) {
	for i := range s {
		s[i] ^= o[i]
	}
}

func (t *tree) add(leaf uint16, sum Sum) {
	branch := leaf >> 8
	if t.leaves[branch] == nil {
		t.leaves[branch] = new([256]Sum)
	}
	t.leaves[branch][leaf&0xff].xor(sum)
	t.branches[branch].xor(sum)
	t.root.xor(sum)
}

func (t *tree) leaf(leaf uint16) Sum {
	if t.leaves[leaf>>8] == nil {
		return Sum{}
	}
	return t.leaves[leaf>>8][leaf&0xff]
}

func (t *tree) set(leaf uint16, sum Sum) {
	sum.xor(t.leaf(leaf))
	t.add(leaf, sum)
}

func (t *tree) branch(branch uint8) BranchLeaves {
	b := BranchLeaves{Branch: branch}
	if t.leaves[branch] != nil {
		b.Leaves = *t.leaves[branch]
	}
	return b
}

// update is one write transaction of the logic.
type update struct {
	c       *Copy
	tx      Tx
	touched map[uint16]Sum // the new fingerprint of each leaf that changed
	failed  error          // of a load
	after   []func()
	left    bool // it took a new site

	leaf uint16 // of the last list that indexed read
	sums []Sum
}

// indexed reads the checksums that the index has for a leaf. It keeps the last list,
// because most changes ask twice. That list is from before the change of the leaf.
func (u *update) indexed(leaf uint16) ([]Sum, error) {
	if u.sums != nil && u.leaf == leaf {
		return u.sums, nil
	}
	return u.readIndex(leaf)
}

func (u *update) readIndex(leaf uint16) ([]Sum, error) {
	u.leaf, u.sums = leaf, append(u.sums[:0], Sum{}) // never nil for a leaf that was read
	err := u.tx.LeafSums(leaf, func(s Sum) { u.sums = append(u.sums, s) })
	return u.sums, err
}

func (u *update) repairIndex() error {
	u.sums = nil
	return u.tx.RepairLeaves()
}

// checkIndex looks for the checksum of a row in the index before the row changes. Damage
// to one of the two makes them differ, and the store then refuses the change. After the
// repair the index has what the table has, and checkLeaf finds what is wrong there.
func (u *update) checkIndex(ch Change) error {
	for _, read := range []func(uint16) ([]Sum, error){u.indexed, u.readIndex} {
		if sums, err := read(ch.Leaf); err != nil || slices.Contains(sums, ch.Sum) {
			return err
		}
	}
	return u.repairIndex()
}

// touch marks the leaf of a row whose checksum is about to change. It comes
// before the change, because a load checks the leaves as they were.
func (u *update) touch(k Key) { u.touchLeaf(k.Leaf()) }

func (u *update) touchLeaf(leaf uint16) { u.touchLeafOf(leaf, false) }

func (u *update) touchLeafOf(leaf uint16, moved bool) {
	if u.failed != nil {
		return
	}
	if u.failed = u.c.load(u.tx, uint8(leaf>>8), u.touched); u.failed == nil {
		u.failed = u.checkLeaf(leaf, moved)
	}
	if u.c.tree.leaves[leaf>>8] == nil {
		u.c.tree.leaves[leaf>>8] = new([256]Sum)
	}
	u.touched[leaf] = Sum{}
}

// checkLeaf compares a leaf with the index before this transaction changes it. The new
// fingerprint comes from the index alone, so after that nothing would show that
// the disk lost a row of the leaf. An empty leaf has nothing to lose, which makes
// the first fill of a copy cheaper. When damage moved a row to the leaf, the memory can
// have the row in a third one, and only an empty leaf shows it.
func (u *update) checkLeaf(leaf uint16, moved bool) error {
	known := u.c.tree.leaf(leaf)
	if _, changed := u.touched[leaf]; changed || known == (Sum{}) && !moved {
		return nil
	}
	sums, err := u.indexed(leaf)
	if err != nil {
		return err
	}
	sum := Sum{}
	for _, s := range sums {
		sum.xor(s)
	}
	if sum == known {
		return nil
	}
	if err := u.c.reload(u.tx, u.touched); err != nil || sum == u.c.tree.leaf(leaf) {
		return err
	}
	return u.repairIndex() // the tables are as they were
}

// touchOld marks the leaf that the store has for a row, which is another one
// when the key or the number of the leaf was damaged. The row then moves.
func (u *update) touchOld(ch Change) {
	if ch.Sum == (Sum{}) || u.failed != nil {
		return
	}
	if u.failed = u.checkIndex(ch); u.failed != nil {
		return
	}
	if ch.Leaf != ch.Key.Leaf() {
		u.touch(ch.Key) // first, so that checkLeaf finds the row in one leaf or the other
		u.then(u.c.movedLeaf)
	}
	u.touchLeafOf(ch.Leaf, ch.Leaf != ch.Key.Leaf())
}

// then runs f after the commit, so memory never has what the store refused.
func (u *update) then(f func()) { u.after = append(u.after, f) }

// update runs f in a write transaction and brings the tree up to date. It
// reads the touched leaves again. Taking the old checksum out of a leaf and
// putting the new one in is less work, but one flipped bit in a stored
// checksum would then make the leaf wrong until the next start.
func (c *Copy) update(f func(*update) error) error {
	_, err := c.updateWith(c.waitForLock, f)
	return err
}

func (c *Copy) waitForLock(f func(Tx) error) (bool, error) { return true, c.store.Update(f) }

func (c *Copy) updateWith(store func(func(Tx) error) (bool, error), f func(*update) error) (bool, error) {
	u := &update{c: c, touched: map[uint16]Sum{}}
	ran, err := store(func(tx Tx) error {
		u.tx = tx
		if err := c.sealRemembered(u); err != nil {
			return err
		}
		if err := f(u); err != nil {
			return err
		}
		if u.failed != nil {
			return u.failed
		}
		for leaf := range u.touched {
			var sum Sum
			if err := tx.LeafSums(leaf, func(s Sum) { sum.xor(s) }); err != nil {
				return err
			}
			u.touched[leaf] = sum
		}
		return nil
	})
	if err != nil || !ran {
		return false, err
	}
	for leaf, sum := range u.touched {
		c.tree.set(leaf, sum)
	}
	for _, f := range u.after {
		f()
	}
	return true, nil
}

// sealBatch bounds how long a seal keeps the programs from writing.
const sealBatch = 512

// sealBatches bounds how long one event takes after a large import. The next
// Tick goes on.
const sealBatches = 32

// sealAll gives every row a checksum, in batches, and reports whether it did.
// A comparison calls it before it reads the tree, because the tree has the
// old checksum of a row that was edited since.
func (c *Copy) sealAll() (bool, error) { return c.sealWith(c.waitForLock) }

func (c *Copy) sealWith(store func(func(Tx) error) (bool, error)) (bool, error) {
	for range sealBatches {
		var st State
		if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
			return false, err
		}
		if st.SealedThrough == st.Seq && st.HeldThrough == c.held {
			return true, nil
		}
		if ran, err := c.sealSome(store); err != nil {
			return false, err
		} else if !ran {
			break
		}
	}
	c.sealAt, c.more = c.now, true
	return false, nil
}

// Seal gives every row a checksum, for a backup, and reports whether State.SealedThrough
// is State.Seq now. When it reports false, a program kept the write lock for more than
// a moment, or wrote again, or there are many rows. The Deadline is then now, and the
// next Tick goes on.
func (c *Copy) Seal(now int64) (Output, bool, error) {
	out, err := c.event(now, func() error {
		_, err := c.sealWith(c.store.TryUpdate)
		return err
	})
	whole := c.seen.SealedThrough == c.seen.Seq
	if err == nil && !whole {
		c.sealAt = c.now
	}
	return out, err == nil && whole, err
}

// sealSome reads and seals the rows in one transaction, so a checksum never
// goes to a later version of a row.
func (c *Copy) sealSome(store func(func(Tx) error) (bool, error)) (bool, error) {
	return c.updateWith(store, func(u *update) error {
		st, err := c.state(u.tx)
		if err != nil {
			return err
		}
		var rows []Change
		read := 0
		through := st.Seq
		if err := u.tx.Changes(st.SealedThrough, func(ch Change) bool {
			if read == sealBatch {
				through = rows[len(rows)-1].Seq
				return false
			}
			read++
			rows = append(rows, ch)
			return true
		}); err != nil {
			return err
		}
		for _, ch := range rows {
			if ch.Sealed {
				continue // sealing it again would hide damage
			}
			if ch.broken() {
				// A clock before 1970, or damage before the first seal.
				if err := c.doubt(u, ch, ""); err != nil {
					return err
				}
				continue
			}
			if err := c.seal(u, ch, ch.Row.Sum()); err != nil {
				return err
			}
		}
		if st, err = c.state(u.tx); err != nil { // a damaged row can have changed it
			return err
		}
		st.SealedThrough, st.HeldThrough = through, c.held
		return u.tx.SetState(st)
	})
}

func (c *Copy) seal(u *update, ch Change, sum Sum) error {
	u.touchOld(ch) // first, because it repairs the index
	u.touch(ch.Key)
	c.checkFuture("", ch.Row)
	return u.tx.Seal(ch.Key, ch.Seq, sum)
}

const farFuture = 24 * 60 * 60 * 1000

// checkFuture reports a clock that is far ahead: its edits win over every
// other until the time that they name.
func (c *Copy) checkFuture(peer string, r Row) {
	if r.Version.At > c.now+farFuture {
		c.alert(AlertFuture, peer, r.Key, r.Version.Stamp)
	}
}
