package replica

import (
	"hash/maphash"
	"slices"
)

// branchLoads is how many branches a copy reads alone after a rest. Each one
// takes 256 reads of the index. For more of them it reads every checksum once.
const branchLoads = 16

// maxMoved is how many changed leaves reload reads. A row that moved is in one of two
// leaves, or of two branches after a rest. A program can wait for the write lock meanwhile.
const maxMoved = 512

// Rest gives back the memory that the copy can fill again from its store: the
// leaves of the tree of fingerprints, up to 1 MiB. It is safe between any two
// events, and is worth it when nothing happened for a while. The root and the
// branches stay, so the announcement of an equal peer reads no row, and an edit
// reads one branch.
//
// Damage can move a row to another leaf of its branch, and the fingerprint of the branch
// stays the same. A comparison under way can have the old leaves. So the copy keeps a
// digest of the leaves of each branch, and finds the move when it reads them again.
func (c *Copy) Rest() {
	for b, leaves := range c.tree.leaves {
		if leaves != nil {
			c.tree.digests[b] = digest(leaves)
		}
	}
	c.tree.leaves = [256]*[256]Sum{}
	c.loads = 0
}

var digestSeed = maphash.MakeSeed()

// digest tells two orders of the same leaves apart, which their fingerprint does not.
func digest(leaves *[256]Sum) uint64 {
	var h maphash.Hash
	h.SetSeed(digestSeed)
	if leaves == nil {
		leaves = new([256]Sum)
	}
	for i := range leaves {
		h.Write(leaves[i][:])
	}
	return h.Sum64()
}

func (c *Copy) loadAll(branches []uint8) error {
	if !slices.ContainsFunc(branches, c.tree.absent) {
		return nil
	}
	return c.store.View(func(tx Tx) error {
		for _, b := range branches {
			if err := c.load(tx, b, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

// absent reports whether a branch has leaves that Rest dropped.
func (t *tree) absent(branch uint8) bool {
	return t.leaves[branch] == nil && t.branches[branch] != Sum{}
}

// load reads the leaves of a branch that Rest dropped. Together they have to give
// the fingerprint that stayed. Touched has the leaves that the open transaction
// changed already.
func (c *Copy) load(tx Tx, branch uint8, touched map[uint16]Sum) error {
	if !c.tree.absent(branch) {
		return nil
	}
	if c.loads++; c.loads > branchLoads {
		return c.reload(tx, touched)
	}
	leaves, all := new([256]Sum), Sum{}
	for i := range leaves {
		if err := tx.Leaf(uint16(branch)<<8|uint16(i), func(l Listed) bool { leaves[i].xor(l.Sum); return true }); err != nil {
			return err
		}
		all.xor(leaves[i])
	}
	if all != c.tree.branches[branch] || digest(leaves) != c.tree.digests[branch] {
		if err := c.reload(tx, touched); err != nil {
			return err
		}
		for i, sum := range leaves {
			if sum != c.tree.leaf(uint16(branch)<<8|uint16(i)) {
				c.distrustIndex()
				break
			}
		}
		return nil
	}
	c.tree.leaves[branch] = leaves
	return nil
}

// reload makes the whole tree again, as Open does. When the store has other
// checksums than the ones that this copy knew, something damaged it meanwhile.
// A row can then be in another leaf, which a comparison under way has passed. So
// that comparison proves nothing, and another follows with every peer. When the
// checksums are not only in other leaves, a row can be gone together with its
// version. Nothing in the store will ever say so, and settle distrusts the copy. A row
// that only moved to another leaf is in one that changed, so mend can put it back.
// With more than maxMoved of them, the scrub does that. The next comparison is right
// before that too, because the tree and the lists both have the row where it is.
func (c *Copy) reload(tx Tx, touched map[uint16]Sum) error {
	var fresh tree
	if err := tx.Sums(fresh.add); err != nil {
		return err
	}
	var changed []uint16
	differs := Sum{}
	check := func(leaf uint16, was, is Sum) {
		if was != is {
			changed = append(changed, leaf)
		}
		differs.xor(was)
		differs.xor(is)
	}
	for b, sum := range c.tree.branches {
		if c.tree.leaves[b] == nil {
			if sum != fresh.branches[b] || sum != (Sum{}) && digest(fresh.leaves[b]) != c.tree.digests[b] {
				for i := range 256 {
					changed = append(changed, uint16(b)<<8|uint16(i))
				}
			}
			differs.xor(sum)
			differs.xor(fresh.branches[b])
			continue
		}
		for i, sum := range c.tree.leaves[b] {
			leaf := uint16(b)<<8 | uint16(i)
			if _, ok := touched[leaf]; !ok {
				check(leaf, sum, fresh.leaf(leaf))
			}
		}
	}
	c.tree = fresh
	if len(changed) == 0 {
		return nil
	}
	if len(changed) <= maxMoved {
		if err := c.findMoved(tx, changed); err != nil {
			return err
		}
	}
	c.missing = c.missing || differs != Sum{}
	c.distrustCompares()
	return nil
}

// reloadFor makes the tree again because the list of a leaf has another sum. When the
// tables have what the tree had, the index hides a row of the leaf.
func (c *Copy) reloadFor(tx Tx, leaf uint16, listed Sum) error {
	if err := c.reload(tx, nil); err != nil {
		return err
	}
	if listed != c.tree.leaf(leaf) {
		c.distrustIndex()
	}
	return nil
}

// distrustIndex makes repair write the index of the leaves again. A list that somebody
// read before can lack a row, so no comparison under way proves anything.
func (c *Copy) distrustIndex() {
	c.reindex = true
	c.distrustCompares()
}

// findMoved makes suspects of the rows that are in another leaf than their own.
func (c *Copy) findMoved(tx Tx, leaves []uint16) error {
	for _, leaf := range leaves {
		if err := tx.Leaf(leaf, func(l Listed) bool {
			if l.Key.Leaf() != leaf {
				c.suspects = append(c.suspects, l.Key)
			}
			return true
		}); err != nil {
			return err
		}
	}
	return nil
}
