package replica

import (
	"bytes"
	"maps"
	"slices"
)

const (
	dayLength = 24 * 60 * 60 * 1000
	// keepLost is how many days a node keeps a lost record after the day on
	// which it was noticed.
	keepLost = 30
)

func (c *Copy) today() int64 { return c.now / dayLength }

// keepFrom is the first day whose records this node still keeps.
func (c *Copy) keepFrom() int64 { return c.today() - keepLost }

// lostDays has the identity and the day of every lost record, and the
// fingerprint of each day.
type lostDays struct {
	day  map[Sum]int64
	sums map[int64]Sum
	// unreadable has the damaged records and the markers. The edit in one can be
	// local, and its writer has to hear that something is missing. A record that
	// a peer sends again is taken out.
	unreadable map[Sum]lostMark
}

// lostMark is what the copy knows of a record that it cannot read, as in
// LostMarker. The day is zero until a scrub puts a marker there.
type lostMark struct{ day, through int64 }

const loadRecords = 1024 // in one page

// loadLost reads the records of the store. The ones that have a local edit
// which no peer confirmed are unsent, as the edit would be if it were in a
// row.
func (c *Copy) loadLost(tx Tx) error {
	c.lost = lostDays{day: map[Sum]int64{}, sums: map[int64]Sum{}, unreadable: map[Sum]lostMark{}}
	var after []byte
	for whole := false; !whole; {
		var records []LostRecord
		var err error
		if after, whole, err = tx.CheckLost(after, loadRecords, func(r CheckedRecord) {
			if r.Marker {
				c.lost.unreadable[r.Sum] = lostMark{r.Day, r.Through}
				return
			}
			if !r.Whole {
				c.lost.unreadable[r.Sum] = lostMark{through: c.seen.Seq}
				return
			}
			c.lost.note(r.Sum, r.Day)
			v := r.Record.Row.Version
			late := v.N > c.held || slices.ContainsFunc(v.Past, func(r Run) bool { return r.Through > c.held })
			if late {
				records = append(records, r.Record)
			}
		}); err != nil {
			return err
		}
		for _, r := range records {
			v := r.Row.Version
			own, err := c.isOwn(tx, v.Site)
			if err != nil {
				return err
			}
			built, err := c.replacedUnsent(tx, v, c.held)
			if err != nil {
				return err
			}
			if own && v.N > c.held || built {
				c.created.append(r)
			}
		}
	}
	return nil
}

// isOwn remembers the answers of the store. Only NewSite adds a site.
func (c *Copy) isOwn(tx Tx, site int64) (bool, error) {
	if own, ok := c.own[site]; ok {
		return own, nil
	}
	own, err := tx.Own(site)
	if err == nil {
		c.own[site] = own
	}
	return own, err
}

// LostRecords is how many lost records this copy keeps, with the ones that nobody
// can read.
func (c *Copy) LostRecords() int { return len(c.lost.day) + len(c.lost.unreadable) }

// noteLost adds a record that is in the store now, or moves it to an earlier
// day. A record that takes the place of its marker is no new loss.
func (c *Copy) noteLost(sum Sum, day int64, reason string) {
	if !c.lost.knows(sum) {
		if c.out.Lost == nil {
			c.out.Lost = map[string]int{}
		}
		c.out.Lost[reason]++
	}
	c.lost.note(sum, day)
}

// note adds a record, or moves it to an earlier day.
func (l *lostDays) note(sum Sum, day int64) {
	delete(l.unreadable, sum)
	old, ok := l.day[sum]
	if ok && old <= day {
		return
	}
	if ok {
		l.flip(old, sum)
	}
	l.day[sum] = day
	l.flip(day, sum)
}

func (l *lostDays) forget(sum Sum) {
	if day, ok := l.day[sum]; ok {
		delete(l.day, sum)
		l.flip(day, sum)
	}
}

// knows reports whether there is or was a record with the checksum. A damaged
// checksum does not stand for another record: the true one is known too.
func (l *lostDays) knows(sum Sum) bool {
	_, whole := l.day[sum]
	_, unreadable := l.unreadable[sum]
	return whole || unreadable
}

func (l *lostDays) flip(day int64, sum Sum) {
	sum.xor(l.sums[day])
	l.sums[day] = sum
	if sum == (Sum{}) {
		delete(l.sums, day)
	}
}

// all is the fingerprint of every record.
func (l *lostDays) all() (all Sum) {
	for _, sum := range l.sums {
		all.xor(sum)
	}
	return all
}

func (l *lostDays) first() (int64, bool) {
	first, ok := int64(0), false
	for day := range l.sums {
		if !ok || day < first {
			first, ok = day, true
		}
	}
	for _, m := range l.unreadable {
		if m.day != 0 && (!ok || m.day < first) {
			first, ok = m.day, true
		}
	}
	return first, ok
}

func (l *lostDays) list(from int64) (days []DaySum) {
	for _, day := range slices.Sorted(maps.Keys(l.sums)) {
		if day >= from && len(days) < maxDays {
			days = append(days, DaySum{Day: day, Sum: l.sums[day]})
		}
	}
	return days
}

// of lists the records of a day in the order of their checksums.
func (l *lostDays) of(day int64) (sums []Sum) {
	for sum, d := range l.day {
		if d == day {
			sums = append(sums, sum)
		}
	}
	slices.SortFunc(sums, compareSums)
	return sums
}

func compareSums(a, b Sum) int { return bytes.Compare(a[:], b[:]) }

// expireLost drops the old days. Every node does it by its own clock, and
// refuses an expired record, so no peer can bring one back.
func (c *Copy) expireLost() error {
	first, ok := c.lost.first()
	if !ok || first >= c.keepFrom() {
		return nil
	}
	return c.update(func(u *update) error {
		u.then(func() {
			maps.DeleteFunc(c.lost.day, func(_ Sum, day int64) bool { return day < c.keepFrom() })
			maps.DeleteFunc(c.lost.sums, func(day int64, _ Sum) bool { return day < c.keepFrom() })
			maps.DeleteFunc(c.lost.unreadable, func(_ Sum, m lostMark) bool { return m.day != 0 && m.day < c.keepFrom() })
		})
		return u.tx.DropLost(c.keepFrom())
	})
}

// mendLost repairs or removes the damaged records of a page, and compares the
// page with the records in memory. It returns the last checksum that it read, and
// whether the page was the last one.
// When a record is gone, the day has another fingerprint than on a peer, so the
// next comparison brings it back. Until then a marker is in its place. A record
// that no peer has is gone, and the alert names its day and its table. A
// comparison that is under way proves nothing: the record can be all that this
// copy had of a row since the begin.
func (c *Copy) mendLost(after []byte, limit int) (last []byte, whole bool, err error) {
	var damaged []CheckedRecord
	seen := map[Sum]bool{}
	if err := c.store.View(func(tx Tx) (err error) {
		last, whole, err = tx.CheckLost(after, limit, func(r CheckedRecord) {
			seen[r.Sum] = true
			if r.Marker {
				return
			}
			// No checksum covers the day.
			day, known := c.lost.day[r.Sum]
			if known && r.Whole {
				r.Damaged = r.Damaged || r.Day != day
				r.Record.Day = day
			}
			if r.Damaged {
				damaged = append(damaged, r)
			}
		})
		return err
	}); err != nil {
		return nil, false, err
	}
	inPage := func(sum Sum) bool {
		return bytes.Compare(sum[:], after) > 0 && (whole || bytes.Compare(sum[:], last) <= 0)
	}
	gone := map[Sum]string{} // the table
	for sum := range c.lost.day {
		if inPage(sum) && !seen[sum] {
			gone[sum] = "" // the stored checksum was damaged
		}
	}
	for sum := range c.lost.unreadable {
		if inPage(sum) && !seen[sum] {
			gone[sum] = "" // the same, of a marker
		}
	}
	if len(damaged) == 0 && len(gone) == 0 {
		return last, whole, nil
	}
	return last, whole, c.update(func(u *update) error {
		for _, r := range damaged {
			if err := u.tx.DropDamagedLost(r.Sum); err != nil {
				return err
			}
			if !r.Whole {
				c.alert(AlertDamagedLost, "", Key{Table: r.Table}, Stamp{At: r.Day * dayLength})
				if c.lost.knows(r.Sum) {
					gone[r.Sum] = r.Table
				}
				continue
			}
			c.alert(AlertDamaged, "", r.Record.Row.Key, r.Record.Row.Version.Stamp)
			if err := u.tx.AddLost(r.Record); err != nil {
				return err
			}
		}
		st, err := c.state(u.tx)
		if err != nil {
			return err
		}
		marks := map[Sum]lostMark{}
		for sum, table := range gone {
			mark, known := c.lost.unreadable[sum]
			if !known {
				mark.through = st.Seq
			}
			if mark.day == 0 {
				mark.day = c.today()
			}
			marks[sum] = mark
			if err := u.tx.MarkLost(LostMarker{Sum: sum, Table: table, Day: mark.day, Through: mark.through}); err != nil {
				return err
			}
		}
		u.then(func() {
			for sum, mark := range marks {
				c.lost.forget(sum)
				c.lost.unreadable[sum] = mark
			}
			if len(gone) > 0 {
				c.distrustCompares()
			}
		})
		return nil
	})
}

// mendUnread is mendLost for the records that somebody just could not read. The
// scrub finds them within a day, and until then no comparison would be complete.
func (c *Copy) mendUnread() error {
	unread := c.unread
	c.unread = nil
	for _, sum := range unread {
		if _, known := c.lost.day[sum]; !known {
			continue
		}
		after := sum
		for i := len(after) - 1; i >= 0; i-- { // the greatest one before it
			if after[i]--; after[i] != 0xff {
				break
			}
		}
		if _, _, err := c.mendLost(after[:], 1); err != nil {
			return err
		}
	}
	return nil
}

// record merges a lost record of a peer.
func (m *merging) record(r LostRecord) error {
	if !r.Possible() {
		m.c.alert(AlertDamaged, m.from.name, r.Row.Key, r.Row.Version.Stamp)
		return nil
	}
	if r.Day < m.c.keepFrom() {
		return nil
	}
	sum := r.Row.Sum()
	old, ok := m.c.lost.day[sum]
	if ok && old <= r.Day {
		return nil
	}
	counts := r.Reason != LostDamaged
	mine, here, err := m.tx.Row(r.Row.Key)
	if err != nil {
		return err
	}
	// A record with the stamp of the row that is here, and with other contents,
	// is about a damaged copy of it. The edit itself did not lose. When the row
	// here is the damaged one, the record can be about the edit.
	if here && !mine.broken() && mine.Version.Stamp == r.Row.Version.Stamp && mine.Row.Sum() != sum {
		counts = false
	}
	winner, err := winnerOf(m.tx, r.Row)
	if err != nil {
		return err
	}
	m.then(func() {
		m.c.noteLost(sum, r.Day, r.Reason)
		m.c.foreignRecord(m.from)
		if ok {
			m.c.compareDay(r.Day)
		}
		if counts {
			m.c.lostAtPeer(m.c.goneWith(r.Row.Key, r.Row.Version, winner, m.st.Seq)...)
		}
	})
	return m.tx.AddLost(r)
}

// compareDay adds a day to the comparisons that are under way. A record that
// moved to it could have left a day that they have not looked at yet.
func (c *Copy) compareDay(day int64) {
	for _, p := range c.peers {
		if cmp := p.compare; cmp != nil && (len(cmp.days) == 0 || !slices.Contains(cmp.days[1:], day)) {
			cmp.days = append(cmp.days, day)
		}
	}
}

// createdLost has the records with a local edit that a peer might not have.
// Such an edit is in no row, so a push would pass over it. A record has no
// change counter, so it has a position here instead. The list is short: a peer that is too far behind
// finds the records in a comparison.
type createdLost struct {
	first   int // the position of records[0]
	records []LostRecord
}

const maxCreated = 256

func (l *createdLost) end() int { return l.first + len(l.records) }

func (l *createdLost) append(r LostRecord) {
	l.records = append(l.records, r)
	if len(l.records) > maxCreated {
		l.records = slices.Clone(l.records[1:])
		l.first++
	}
}

func (l *createdLost) after(position int) ([]LostRecord, bool) {
	if position < l.first {
		return nil, false
	}
	return l.records[position-l.first:], true
}
