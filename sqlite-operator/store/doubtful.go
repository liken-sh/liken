package store

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// unprovenBytes bounds the contents that a salvage keeps in memory.
const unprovenBytes = 32 << 20

// wholeOrUnproven notes a row that is not whole, and can be an edit nevertheless.
func (s *salvage) wholeOrUnproven(t *salvageTable, c replica.Change, row *sqlite3.Stmt) bool {
	if s.regains && c.Sealed && s.sites[c.Version.Site] && c.Version.N > s.first.found {
		s.found.ownSealed = true
	}
	if s.whole(t, c, row) {
		return true
	}
	if s.found.GuessedSchema && !s.proven[t.Name] {
		return false
	}
	if s.loose && s.ofTable && !c.Version.Dead {
		// The page of a version does not say of which table it is, but these contents are.
		s.keepUnproven(c)
	} else if s.regains && c.Version.Dead {
		if s.ofVersions || s.onlySealed {
			s.keepUnproven(c)
		} else if v := c.Version; v.N == c.Seq && v.At > 0 && s.sites[v.Site] {
			s.unsureVersions[v.Stamp] = c.Key
		}
	} else if s.loose && !c.Sealed && s.fits(t, c, row) {
		c.Version.Columns, c.Version.Dead = nil, true // Only the count has it.
		s.keepUnproven(c)
	} else if !s.loose && (s.failed.log || s.hasNewNumber(c)) {
		s.keepUnproven(c)
	}
	return false
}

// hasNewNumber is whether the row could be one that got its number from repairCounter.
// The copy got a new site then, and the version has the old site and the old number.
// Damage can look the same, so nothing proves the version.
func (s *salvage) hasNewNumber(c replica.Change) bool {
	v := c.Version
	return s.stateKnown && !c.Sealed && v.Possible() && v.At > 0 && v.Site != s.state.Site && s.sites[v.Site] && v.N < c.Seq && c.Seq <= s.state.Seq
}

// keepUnproven notes a row of a file with a broken log, whose version and contents
// can be of two edits. Its key is in the table and in the shadow table, so damage did
// not make the row up. The number of the version says nothing sure about the contents,
// so other contents of the same row stay too.
func (s *salvage) keepUnproven(c replica.Change) {
	if c.Seq <= 0 || c.Seq > math.MaxInt64/2 {
		return
	}
	if s.onlySealed {
		s.leaveBehind(c)
		return
	}
	id := string(c.Key.Append(nil))
	before := s.unproven[id]
	if len(before) == 0 && len(s.unproven) >= maxSalvageKeys {
		return
	}
	same := func(b replica.Change) bool { return contentsSum(b) == contentsSum(c) }
	at := slices.IndexFunc(before, same)
	if at < 0 && s.unprovenSize+rowSize(c) > unprovenBytes {
		c.Version.Columns, c.Version.Dead = nil, true // Only the count has it.
		at = slices.IndexFunc(before, same)
	}
	if at < 0 {
		s.unproven[id] = append(before, c)
		s.unprovenSize += rowSize(c)
	} else if before[at].Seq < c.Seq {
		before[at] = c
	}
}

func contentsSum(c replica.Change) replica.Sum {
	return replica.Row{Key: c.Key, Version: replica.Version{Dead: c.Version.Dead, Columns: c.Version.Columns}}.Sum()
}

// takeUnproven merges these rows as doubtful ones, after everything that is whole. The
// row with the latest number wins, and the others go to liken_lost. That can report
// an edit that a later one replaced, because nothing shows which of the two it is.
//
// A deletion does not come back. It would say nothing that a person could use, and
// the row that it deleted can be the only copy.
func (s *salvage) takeUnproven() error {
	var rows []replica.Change
	newest := int64(0)
	if err := s.into.View(func(tx replica.Tx) error {
		if err := s.countBehind(tx); err != nil {
			return err
		}
		// The table of a version is not always sure, and two edits can have one number.
		type edit struct {
			key [16]byte
			n   int64
		}
		of := func(key replica.Key, n int64) edit { return edit{keyID(replica.Key{Values: key.Values}), n} }
		withContents := map[edit]bool{}
		for _, changes := range s.unproven {
			for _, c := range changes {
				if !c.Version.Dead {
					withContents[of(c.Key, c.Seq)] = true
				}
			}
		}
		for stamp, key := range s.unsureVersions {
			seen, _, err := s.sawStamp(tx, key, stamp)
			if err != nil {
				return err
			}
			if !seen && !withContents[of(key, stamp.N)] {
				s.found.LeftOut++
			}
		}
		for _, changes := range s.unproven {
			for _, c := range changes {
				if s.regains && c.Version.Dead && withContents[of(c.Key, c.Seq)] {
					continue // Another page has the contents.
				}
				if c.Version.At <= time.Now().UnixMilli() {
					newest = max(newest, c.Version.At)
				}
				back, found, err := tx.Row(c.Key)
				if err != nil {
					return err
				}
				switch {
				case c.Version.Dead && (!found || !s.saw(back, c.Version.Stamp)):
					s.found.LeftOut++
				case !c.Version.Dead && (!found || contentsSum(back) != contentsSum(c)):
					rows = append(rows, c)
				}
			}
		}
		return nil
	}); err != nil || len(rows) == 0 {
		return err
	}
	if newest == 0 {
		newest = time.Now().UnixMilli()
	}
	for _, c := range rows {
		// A doubtful version has a time under zero, and has seen no other. The same
		// file always gives the same versions, so a second salvage adds nothing.
		c.Version.Stamp = replica.Stamp{At: -newest, Site: s.doubtfulSite, N: c.Seq}
		c.Version.From, c.Version.Past = c.Seq, nil
		s.found.Doubtful++
		if err := s.add(c.Row, rowSize(c)); err != nil {
			return err
		}
	}
	return s.flush()
}

// sawStamp looks in every table that can have the key. claimed is whether a version has
// the number in its run, which can be of another edit.
func (s *salvage) sawStamp(tx replica.Tx, key replica.Key, stamp replica.Stamp) (seen, claimed bool, err error) {
	for _, t := range s.schema.Tables {
		row, found, err := tx.Row(replica.Key{Table: t.Name, Values: key.Values})
		if err != nil {
			return true, claimed, err
		}
		claimed, seen = claimed || found && row.Version.Saw(stamp), seen || found && s.saw(row, stamp)
	}
	return seen, claimed, nil
}

// countUnproven counts without a copy to compare with, so the numbers can be too high.
func (s *salvage) countUnproven() {
	_ = s.countBehind(nil)
	for _, changes := range s.unproven {
		for _, c := range changes {
			if c.Version.Dead {
				s.found.LeftOut++
			} else {
				s.found.Doubtful++
			}
		}
	}
}

// siteForDoubtful is a site for nothing but the doubtful rows of this file. With the
// site of the damaged version, a program that edits such a row would claim to have
// seen an edit that perhaps only another node has.
func (s *salvage) siteForDoubtful() int64 {
	if !s.stateKnown {
		return NewSite()
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "the doubtful rows of site %d", s.state.Site))
	return int64(binary.BigEndian.Uint64(sum[:])>>2) + 1
}
