package replica

import (
	"bytes"
	"slices"
)

// The answers to the questions of a comparison. Each one is made from the
// question and the store alone, so a lost or a repeated question does no harm. A copy
// that has too many new rows to seal at once does not answer, and the peer
// asks again later.

func (c *Copy) tellRoot(p *peer, m Message, q AskRoot) error {
	if sealed, err := c.sealAll(); err != nil || !sealed {
		return err
	}
	var st State
	if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
		return err
	}
	answer := TellRoot{Request: q.Request, Whole: st.Whole, Losses: c.losses, Moves: c.moves, LostFrom: c.keepFrom(), Days: c.lost.list(c.keepFrom())}
	if q.Root != c.tree.root {
		branches := c.tree.branches
		answer.Branches = &branches
	}
	c.reply(p, m, answer)
	return nil
}

func (c *Copy) tellLeaves(p *peer, m Message, q AskLeaves) error {
	if sealed, err := c.sealAll(); err != nil || !sealed {
		return err
	}
	branches := q.Branches[:min(len(q.Branches), askBranches)]
	if err := c.loadAll(branches); err != nil {
		return err
	}
	answer := TellLeaves{Request: q.Request}
	for _, b := range branches {
		answer.Branches = append(answer.Branches, c.tree.branch(b))
	}
	c.reply(p, m, answer)
	return nil
}

// versionsItems bounds the work of one answer with versions.
const versionsItems = 4096

func (c *Copy) tellVersions(p *peer, m Message, q AskVersions) error {
	if sealed, err := c.sealAll(); err != nil || !sealed {
		return err
	}
	answer := TellVersions{Request: q.Request}
	ch, items := chunk{}, 0
	after := q.After
	err := c.store.View(func(tx Tx) error {
		for _, leaf := range q.Leaves[:min(len(q.Leaves), askLeaves)] {
			if err := c.load(tx, uint8(leaf>>8), nil); err != nil {
				return err
			}
			rows, sum, err := listLeaf(tx, leaf, after)
			if err != nil {
				return err
			}
			l := LeafVersions{Leaf: leaf}
			if sum != c.tree.leaf(leaf) { // as in compareLeaf
				if err := c.reloadFor(tx, leaf, sum); err != nil {
					return err
				}
			}
			after = nil
			for _, r := range rows {
				if !r.Stamp.possible() {
					// The peer then sends its version, and the merge mends the row.
					c.suspects = append(c.suspects, r.Key)
					c.moves++
					continue
				}
				size := len(r.key) + 48
				if l.More = !ch.fits(size) || items == versionsItems; l.More {
					break
				}
				l.Listed = append(l.Listed, r.Listed)
				ch.bytes += size
				items++
			}
			if l.More && len(l.Listed) == 0 {
				return nil // the next question starts with this leaf
			}
			answer.Leaves = append(answer.Leaves, l)
			ch.bytes += 8
			if l.More {
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.reply(p, m, answer)
	return nil
}

type listedKey struct {
	key []byte
	Listed
}

// listLeaf sorts the rows of a leaf by their encoded keys, so that an answer
// can stop in the middle of a leaf. The sum is of the whole leaf.
func listLeaf(tx Tx, leaf uint16, after []byte) (rows []listedKey, sum Sum, err error) {
	err = tx.Leaf(leaf, func(l Listed) bool {
		sum.xor(l.Sum)
		// A key over MaxRow belongs to a row that cannot leave the node.
		if key := l.Key.Append(nil); bytes.Compare(key, after) > 0 && len(key) <= MaxRow {
			rows = append(rows, listedKey{key, l})
		}
		return true
	})
	slices.SortFunc(rows, func(a, b listedKey) int { return bytes.Compare(a.key, b.key) })
	return rows, sum, err
}

func (c *Copy) tellRows(p *peer, m Message, q AskRows) error {
	push, ch := Push{}, chunk{}
	answer := TellRows{Request: q.Request}
	err := c.store.View(func(tx Tx) error {
		for _, key := range q.Keys {
			row, ok, err := tx.Row(key)
			if err != nil {
				return err
			}
			if ok && !c.add(&push, &ch, p, row) {
				return nil
			}
			answer.Answered++
		}
		return nil
	})
	answer.Rows = push.Rows
	c.reply(p, m, answer)
	return err
}

func (c *Copy) tellLost(p *peer, m Message, q AskLost) error {
	answer := TellLost{Request: q.Request, Day: q.Day, After: q.After}
	sums := c.lost.of(q.Day)
	from, found := slices.BinarySearchFunc(sums, q.After, compareSums)
	if found {
		from++
	}
	place := map[Sum]int{}
	for i, sum := range sums[from:] {
		if i < maxItems {
			place[sum] = i
		}
	}
	records := make([]*LostRecord, len(place))
	if err := c.store.View(func(tx Tx) error {
		return tx.Lost(q.Day, func(r LostRecord) bool {
			if i, ok := place[r.Row.Sum()]; ok {
				records[i] = &r
			}
			return true
		})
	}); err != nil {
		return err
	}
	ch := chunk{}
	read := 0
	for i, r := range records {
		if r == nil {
			c.unread = append(c.unread, sums[from+i])
			read++ // it is damaged, and the peer can have the ones after it
			continue
		}
		size := len(r.Row.Append(nil)) + 32
		if !ch.fits(size) {
			break
		}
		answer.Records = append(answer.Records, *r)
		ch.bytes += size
		read++
	}
	answer.More = len(answer.Records) > 0 && read < len(sums)-from
	c.reply(p, m, answer)
	return nil
}
