package replica

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Answer tells a program that enough durable copies have its edits, or that
// the wait is not possible.
type Answer struct {
	ID      uint64
	Durable int64 // the counter that it waited for
	// Overwritten has the row of each edit that is gone: it lost to an edit
	// which never saw it. When a later edit was built on it and that one lost, it is gone too,
	// on whatever node somebody made the later one. A version is a whole row, so
	// nobody can tell whether the later one had replaced the same column. A row
	// can also be here with no need, and then the program reads it once more.
	//
	// A wait whose two numbers are equal covers everything that the copy has. It has
	// every row that is doubtful now, and no other one, and Unnamed is how many more of
	// them there are. The program writes a doubtful row again to make
	// it an edit, also when it has the right contents.
	Overwritten []Key
	// Unnamed is how many more edits can be overwritten. When it is over zero,
	// Overwritten is incomplete: too many edits lost before the program asked
	// for this copy to keep their keys, a lost record is damaged, or an edit left
	// no trace. The program reads every row that it wrote again.
	Unnamed int
	// Replaced is whether other contents took the place of a doubtful row since the
	// program read. Only an answer to a wait for everything has it.
	Replaced bool
	Err      error
}

// ErrSiteChanged is the error of an Answer when the copy has another site
// than the one of the wait. The counter could then name another edit, so the
// program reads its rows again.
var ErrSiteChanged = errors.New("the copy has another site")

type wait struct {
	id            uint64
	site          int64
	from, through int64
	overwritten   map[string]Key // by the encoded key, at most maxTold
	more          int            // the losses over that
	unnamed       map[int64]bool // the losses whose key is forgotten
	// rows has the key of each edit that was in the table when the program asked, for
	// the first maxTold of them.
	rows map[int64]Key
	// exact is whether an extra push can prove the wait: each edit has its own key in
	// rows. It did so at the peers in proved, and one in refused did not take a
	// row on the link with that token.
	exact   bool
	proved  map[*peer]bool
	refused map[*peer]uint64
	damaged int // the lost records that this copy cannot read
}

func (w *wait) covers(r Run) bool {
	return r.Site == w.site && max(w.from+1, r.From) <= min(w.through, r.Through)
}

func (w *wait) overwrite(t toldEdits) {
	delete(w.unnamed, nameless(t.Run))
	if len(w.overwritten) >= maxTold {
		w.more++ // or it has the name already, which would take a search
		return
	}
	if w.overwritten == nil {
		w.overwritten = map[string]Key{}
	}
	w.overwritten[t.id] = t.key
}

// names has the rows in the order of their encoded keys.
func (w *wait) names() (keys []Key) {
	for _, id := range slices.Sorted(maps.Keys(w.overwritten)) {
		keys = append(keys, w.overwritten[id])
	}
	return keys
}

// nameless is where a wait counts a loss whose key is forgotten. A run counts
// apart from the edit with its last number, which can be of another row.
func nameless(r Run) int64 {
	if r.From < r.Through {
		return -r.Through
	}
	return r.Through
}

// toldEdits is one lost edit of a row, or every number that an edit in a
// damaged row can have. Most of those belong to other rows, so a program can
// be told to read a row again that it did not write.
type toldEdits struct {
	key Key
	id  string // the encoded key
	Run
}

// goneWith has what the programs of this copy must hear of when a version loses.
// Last is a counter that no edit under the version is over.
func (c *Copy) goneWith(key Key, loser Version, winner *Version, last int64) (told []toldEdits) {
	gone := loser.goneWith(c.site, winner, last)
	if len(gone) == 0 {
		return nil
	}
	id := string(key.Append(nil))
	for _, r := range gone {
		told = append(told, toldEdits{key, id, r})
	}
	return told
}

// Wait answers when Config.Copies durable copies have the edits with a
// counter over from and not over through. The program reads the site and both
// numbers from the State in the transaction of its edits, before and after
// them. Two equal numbers ask for everything that the copy has at that counter, the
// rows of other nodes too. The id names the wait in the Answer and in Cancel.
func (c *Copy) Wait(now int64, id uint64, site, from, through int64) (Output, error) {
	return c.event(now, func() error {
		var st State
		if err := c.store.View(func(tx Tx) (err error) { st, err = c.state(tx); return err }); err != nil {
			return err
		}
		var refused error
		switch {
		case site != st.Site:
			refused = fmt.Errorf("waiting for changes of the site %d: %w, %d", site, ErrSiteChanged, st.Site)
		case from < 0 || from > through || through > st.Seq:
			refused = fmt.Errorf("waiting for the changes %d to %d: want two values of the change counter, the smaller one first and none over %d", from, through, st.Seq)
		}
		if refused != nil {
			c.out.Answers = append(c.out.Answers, Answer{ID: id, Err: refused})
			return nil
		}
		w := &wait{id: id, site: site, from: from, through: through}
		if err := c.store.View(func(tx Tx) error { return c.findLost(tx, w) }); err != nil {
			return err
		}
		c.waits = append(c.waits, w)
		for _, p := range c.peers {
			if p.durable && p.confirmed < through {
				// The peer has the rows, or gets them with this message, and
				// must not collect more before it merges.
				if err := c.push(p, true); err != nil {
					return err
				}
			}
		}
		if from == through {
			// The program waits for the rows of other nodes too.
			return c.compareLacking(func(p *peer) bool { return !p.lacks.hasRows(through) })
		}
		return nil
	})
}

// findLost finds the edits that lost before the program asked.
func (c *Copy) findLost(tx Tx, w *wait) error {
	w.unnamed, w.rows = map[int64]bool{}, map[int64]Key{}
	w.proved, w.refused = map[*peer]bool{}, map[*peer]uint64{}
	for _, r := range c.toldBefore {
		if w.covers(r) {
			w.unnamed[nameless(r)] = true
		}
	}
	for _, t := range c.told {
		if w.covers(t.Run) {
			w.overwrite(t)
		}
	}
	present := int64(0)
	if err := tx.Changes(w.from, func(ch Change) bool {
		if ch.Seq <= w.through {
			present++
			if len(w.rows) < maxTold && ch.Version.Site == w.site {
				w.rows[ch.Seq] = ch.Key
			}
			if _, lost := c.lost.day[ch.Row.Sum()]; lost {
				// A peer found it, and this copy did not yet.
				for _, t := range c.goneWith(ch.Key, ch.Version, nil, c.opened) {
					if w.covers(t.Run) {
						w.overwrite(t)
					}
				}
			}
		}
		return ch.Seq < w.through
	}); err != nil {
		return err
	}
	w.exact = w.from < w.through && int64(len(w.rows)) == w.through-w.from
	if present == w.through-w.from {
		return nil // every edit is still in the table
	}
	days, err := tx.LostDays()
	if err != nil {
		return err
	}
	read := 0
	var failed error
	for _, day := range days {
		if err := tx.Lost(day, func(r LostRecord) bool {
			read++
			failed = c.nameLost(tx, w, r)
			return failed == nil
		}); err != nil || failed != nil {
			return cmp.Or(err, failed)
		}
	}
	w.damaged = max(len(c.lost.day)-read, 0)
	for _, m := range c.lost.unreadable {
		if w.from < m.through {
			w.damaged++
		}
	}
	return nil
}

// nameLost names the row of a lost record, when the program of a wait wrote the
// version or one under it. The losses since the start are also in c.told.
func (c *Copy) nameLost(tx Tx, w *wait, r LostRecord) error {
	covered := func(t toldEdits) bool { return w.covers(t.Run) }
	// The edit is still in a row when only a copy of it was damaged.
	if r.Reason == LostDamaged || !slices.ContainsFunc(c.goneWith(r.Row.Key, r.Row.Version, nil, c.opened), covered) {
		return nil
	}
	winner, err := winnerOf(tx, r.Row)
	if err != nil {
		return err
	}
	for _, t := range c.goneWith(r.Row.Key, r.Row.Version, winner, c.opened) {
		if covered(t) {
			w.overwrite(t)
		}
	}
	return nil
}

// winnerOf is the version that is here in the place of one that lost. It is nil
// when what that one saw says nothing.
func winnerOf(tx Tx, loser Row) (*Version, error) {
	mine, here, err := tx.Row(loser.Key)
	if err != nil || !here || mine.broken() || mine.Version.Doubtful() || Compare(mine.Row, loser) <= 0 {
		return nil, err
	}
	return &mine.Version, nil
}

func (c *Copy) endWaits() {
	for _, w := range c.waits {
		c.out.Answers = append(c.out.Answers, Answer{ID: w.id, Err: ErrSiteChanged})
	}
	c.waits = nil
}

// Cancel ends a wait whose program is gone.
func (c *Copy) Cancel(id uint64) {
	c.waits = slices.DeleteFunc(c.waits, func(w *wait) bool { return w.id == id })
}

func (c *Copy) overwritten(t toldEdits) {
	for _, w := range c.waits {
		if w.covers(t.Run) {
			w.overwrite(t)
		}
	}
}

// maxTold bounds the names in one answer, and the memory for a program that asks
// after the receipt came. The winner arrives soon and leaves a lost record here.
const maxTold = 256

// maxToldBefore bounds the numbers of the edits whose keys are forgotten. A
// Run has 24 bytes. An answer counts fewer when even more edits lost.
const maxToldBefore = 1 << 16

// lostAtPeer notes the loss of local edits, for the programs that ask later.
func (c *Copy) lostAtPeer(told ...toldEdits) {
	for _, t := range told {
		c.told = append(c.told, t)
		if len(c.told) > maxTold {
			c.toldBefore = append(c.toldBefore, c.told[0].Run)
			c.told = slices.Clone(c.told[1:])
		}
		if len(c.toldBefore) > maxToldBefore {
			c.toldBefore = slices.Clone(c.toldBefore[maxToldBefore/2:])
		}
		c.overwritten(t)
	}
}

// proves reports whether a peer has what a wait is for.
func (p *peer) proves(w *wait) bool {
	return w.proved[p] || p.confirmed >= w.through && (w.from < w.through || p.lacks.hasRows(w.through))
}

// keepProving makes a comparison due with each durable peer that an open wait still
// needs. It runs after every event, whatever the event was: a comparison that was
// not complete, a peer that is durable only now, a new link or a new site can each
// take a proof away. So a wait ends a few comparisons after the last such
// event, also when the other nodes write all the time.
func (c *Copy) keepProving() {
	for _, p := range c.peers {
		if p.durable && p.connected && p.compare == nil && slices.ContainsFunc(c.waits, p.needsCompare) {
			p.stale = true
		}
	}
}

// needsCompare reports whether no receipt that is still to come can prove what a wait
// is for. A receipt says nothing about the rows of other nodes, or about a
// stream that no comparison reached.
func (p *peer) needsCompare(w *wait) bool {
	receipts := p.confirmed < w.through && p.based == p.stream && len(p.chunks) > 0
	return !p.proves(w) && !receipts && !p.canProve(w)
}

func (c *Copy) answerWaits() (err error) {
	c.waits = slices.DeleteFunc(c.waits, func(w *wait) bool {
		copies := 0
		if c.config.Durable && c.config.Registered {
			copies++
		}
		for _, p := range c.peers {
			if p.durable && p.proves(w) {
				copies++
			}
		}
		if copies < c.config.Copies || err != nil {
			return false
		}
		if err = c.countGone(w); err != nil {
			return false
		}
		c.out.Answers = append(c.out.Answers, Answer{
			ID: w.id, Durable: w.through, Overwritten: w.names(), Unnamed: w.more + len(w.unnamed) + w.damaged,
			Replaced: w.from == w.through && w.through < c.replaced,
		})
		return true
	})
	return err
}

// countGone adds what only the moment of the answer can tell.
func (c *Copy) countGone(w *wait) error {
	if w.from == w.through {
		return c.nameDoubtful(w)
	}
	if w.more+len(w.unnamed)+w.damaged > 0 {
		return nil // the program reads every row that it wrote again anyway
	}
	return c.store.View(func(tx Tx) error {
		gone, err := c.unexplained(tx, w)
		w.more += gone
		return err
	})
}

// unexplained counts the edits of a wait that left no trace since the program asked.
// A disk that lost a row together with its version leaves nothing that says so, and
// a program must not hear that such an edit is durable. When an edit lost, the answer
// names its row already.
//
// An edit that was gone when the program asked is not counted. Over a long life most
// numbers are in no row and no record, with no damage: a row keeps only the last runs
// of its history, and a lost record goes after 30 days.
func (c *Copy) unexplained(tx Tx, w *wait) (gone int, err error) {
	for n, key := range w.rows {
		if _, told := w.overwritten[string(key.Append(nil))]; told {
			continue
		}
		ch, ok, err := tx.Row(key)
		if err != nil {
			return 0, err
		}
		dropped := !ok && !tx.Knows(Row{Key: key, Version: Version{Dead: true}}) // the whole table
		cut := len(ch.Version.Past) >= MaxPast
		if !dropped && !cut && !(ok && ch.Version.Saw(Stamp{Site: w.site, N: n})) {
			gone++
		}
	}
	return gone, nil
}

// nameDoubtful names each row that is doubtful now, for a program that read its
// rows again and waits for everything. It can have found its edit in one, and any
// whole version still wins against that. When one did since the program read,
// Answer.Replaced says so.
func (c *Copy) nameDoubtful(w *wait) error {
	total := 0
	for _, n := range c.doubtful {
		total += int(n)
	}
	if total == 0 {
		return nil
	}
	named := len(w.overwritten)
	err := c.store.View(func(tx Tx) error {
		return tx.DoubtfulRows(maxTold-named, func(k Key) bool {
			w.overwrite(toldEdits{key: k, id: string(k.Append(nil))})
			return true
		})
	})
	w.more += max(0, total-(len(w.overwritten)-named))
	return err
}
