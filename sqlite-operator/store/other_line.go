package store

import (
	"errors"
	"slices"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// behind is an edit of the commits after a gap in the log that does not come back.
type behind struct {
	key   replica.Key
	sum   replica.Sum // of the contents
	stamp replica.Stamp
	seq   int64
	own   bool        // It is an edit of this copy with a checksum.
	whole replica.Sum // that checksum
}

type behindID struct {
	key [16]byte
	sum replica.Sum
}

// leaveBehind notes an edit that only counts. A process that is killed during a large commit
// leaves whole frames that SQLite never showed, and a power cut can lose any part of a
// commit. So an edit after a gap can be of a transaction that nobody saw, or be a part of
// one. Only a number proves that these commits were synced: see firstOpen.
func (s *salvage) leaveBehind(c replica.Change) {
	if len(s.behind) < maxHalves {
		b := behind{c.Key, contentsSum(c), c.Version.Stamp, c.Seq, c.Sealed && s.sites[c.Version.Site], c.Sum}
		s.behind[behindID{keyID(c.Key), b.sum}] = b
	}
}

// countBehind counts one edit for each key at most, because nothing shows how many it had.
func (s *salvage) countBehind(tx replica.Tx) error {
	counted := map[[16]byte]bool{}
	for _, b := range s.behind {
		// The table of a version is not always sure.
		id := keyID(replica.Key{Values: b.key.Values})
		if counted[id] || slices.ContainsFunc(s.unproven[string(b.key.Append(nil))], func(c replica.Change) bool {
			return contentsSum(c) == b.sum || c.Version.Dead && c.Seq == b.seq // Contents over the limit have no sum.
		}) {
			continue // The part of the log that SQLite shows has it too.
		}
		if tx != nil {
			here, found, err := tx.Row(b.key)
			if err != nil {
				return err
			}
			if found && contentsSum(here) == b.sum {
				continue
			}
			if known, err := hasLost(tx, b.whole); err != nil {
				return err
			} else if found && b.own && known {
				continue // It lost against the row of the table.
			}
			seen, claimed, err := s.sawStamp(tx, b.key, b.stamp)
			if err != nil {
				return err
			} else if seen && b.stamp.At != 0 {
				continue
			}
			// When the agent is killed during a seal, the edits of that seal are there.
			s.found.ownSealed = s.found.ownSealed || b.own && !claimed
		}
		counted[id] = true
		s.found.LeftOut++
	}
	return nil
}

// saw is whether a version was built on an edit behind the gap. When a program goes on after
// the damage, it gives numbers a second time, see isTwice. A version that has such a number in
// its run can be of the other edit, so that proves nothing.
func (s *salvage) saw(here replica.Change, stamp replica.Stamp) bool {
	return here.Version.Stamp == stamp || !s.isTwice(stamp) && here.Version.Saw(stamp)
}

func (s *salvage) isTwice(stamp replica.Stamp) bool {
	return s.sites[stamp.Site] && (!s.first.known || s.first.sealed < stamp.N && stamp.N <= s.first.found)
}

// readLaterLog reads the database with the later commits, and also the leaves that no tree
// reaches. When no number proves these commits, only their rows with a checksum come back.
// The agent adds one after it has seen a commit, and a row of another node has one from
// there, so somebody committed them.
func (s *salvage) readLaterLog(dir string, log brokenLog) error {
	held, err := s.confirmedIn(dir, log)
	if err != nil {
		return err
	}
	if !s.first.lacks(held) {
		before := log
		before.later = log.pages
		if err := s.looseLeaves(dir, before); err != nil || s.ctx.Err() != nil {
			return err
		}
		s.onlySealed = true
		defer func() { s.onlySealed = false }()
	}
	if err := s.readLater(dir, log); err != nil || s.ctx.Err() != nil {
		return err
	}
	return s.looseLeaves(dir, log)
}

// confirmedIn is the number of edits that another node confirmed, as the later commits have
// it. It is 0 when nothing can be read.
func (s *salvage) confirmedIn(dir string, log brokenLog) (held int64, err error) {
	view, file, err := flatView(dir, log, nil, &s.failed)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	d, err := openDamaged(s.ctx, view)
	if err != nil {
		return 0, err
	}
	_, err = d.attempt(s.ctx, func() (error, error) {
		return each(d.c, func(row *sqlite3.Stmt) error { held = row.ColumnInt64(0); return nil }, `SELECT held_through FROM liken_state`), nil
	})
	return held, errors.Join(err, d.close())
}
