package replica

import "cmp"

// merging is one transaction that merges rows of a peer.
type merging struct {
	*update
	c       *Copy
	from    *peer
	st      State // at the begin
	puts    int64
	results []Result
}

// merge keeps the greater version of each row, and records a loser that the
// winner did not see. The results are for the rows only.
func (c *Copy) merge(from *peer, rows []Row, lost []LostRecord) ([]Result, error) {
	if len(rows) == 0 && len(lost) == 0 {
		return nil, nil
	}
	var results []Result
	err := c.update(func(u *update) error {
		m := &merging{update: u, c: c, from: from}
		var err error
		if m.st, err = c.state(u.tx); err != nil {
			return err
		}
		for _, r := range rows {
			result, err := m.row(r)
			if err != nil {
				return err
			}
			m.results = append(m.results, result)
		}
		for _, r := range lost {
			if err := m.record(r); err != nil {
				return err
			}
		}
		results = m.results
		return m.finish()
	})
	return results, err
}

// readSite runs when this transaction can have taken a new site.
func (m *merging) readSite() error {
	st, err := m.c.state(m.tx)
	m.st.Site = st.Site
	return err
}

// finish moves SealedThrough over the rows of this transaction, so the next
// seal does not read them again.
func (m *merging) finish() error {
	st, err := m.c.state(m.tx)
	if err != nil || st.Seq == m.st.Seq {
		return err
	}
	if m.st.SealedThrough == m.st.Seq {
		st.SealedThrough = st.Seq
	}
	st.HeldThrough = m.c.held
	return m.tx.SetState(st)
}

func (m *merging) row(in Row) (Result, error) {
	if !in.Version.Possible() {
		m.c.alert(AlertDamaged, m.from.name, in.Key, in.Version.Stamp)
		return Refused, nil
	}
	if !m.tx.Knows(in) {
		m.then(func() { m.from.unknown++ })
		return Refused, nil
	}
	mine, ok, err := m.tx.Row(in.Key)
	if err != nil {
		return 0, err
	}
	if err := m.checkWentBack(in, mine, ok); err != nil {
		return 0, err
	}
	m.c.checkFuture(m.from.name, in)
	if !ok {
		if err := m.loseStray(in); err != nil {
			return 0, err
		}
		return Held, m.put(in)
	}
	if mine.broken() {
		if err := m.c.doubt(m.update, mine, m.from.name); err != nil {
			return 0, err
		}
		if err := m.readSite(); err != nil {
			return 0, err
		}
		m.puts++
		if mine, _, err = m.tx.Row(in.Key); err != nil {
			return 0, err
		}
	}
	inSum, mineSum := in.Sum(), mine.Row.Sum()
	if mine.misplaced() {
		m.then(func() { m.c.suspects = append(m.c.suspects, mine.Key) })
	}
	if inSum == mineSum {
		return Held, nil
	}
	incomingWins := Compare(in, mine.Row) > 0
	winner, loser := mine.Row, in
	if incomingWins {
		winner, loser = in, mine.Row
	}
	if loser.Version.Doubtful() {
		if !winner.Version.Doubtful() {
			// The nodes that have the doubtful one do not know of this one.
			m.then(func() { m.c.doubted = true })
		}
		if !loser.Version.sameContents(winner.Version) {
			if err := m.lose(loser, &winner.Version, LostDamaged); err != nil {
				return 0, err
			}
		}
		if !incomingWins {
			return Held, nil
		}
		if mine.Version.Site == m.st.Site && in.Version.Site == m.st.Site {
			// What was damaged here can be an edit of this copy that is later
			// than the incoming one. The next edit would continue the run of the
			// incoming one, and must not claim that it saw that.
			if err := m.c.distrust(m.update); err != nil {
				return 0, err
			}
			if err := m.readSite(); err != nil {
				return 0, err
			}
		}
		m.touchOld(mine)
		if !mine.Version.sameContents(in.Version) {
			m.replaced()
		}
		return Held, m.put(in)
	}
	reason := LostToLaterEdit
	twice := winner.Version.Site == loser.Version.Site && winner.Version.N == loser.Version.N
	if twice {
		// The run of the winner contains this number, but it means the
		// winner's own edit.
		reason = LostSameStamp
		m.c.alert(AlertSameStamp, m.from.name, in.Key, in.Version.Stamp)
	}
	unseen := twice || !winner.Version.Saw(loser.Version.Stamp)
	if incomingWins && !unseen {
		if unseen, err = m.forgets(in.Version, mine.Version); err != nil {
			return 0, err
		}
	}
	if unseen {
		if err := m.lose(loser, &winner.Version, reason); err != nil {
			return 0, err
		}
	}
	if incomingWins {
		m.touchOld(mine) // of an edit that has no checksum yet
		return Held, m.put(in)
	}
	if unseen {
		return Lost, nil
	}
	return Held, nil
}

// loseStray records what a table has for a row that has no version. The scrub
// did not come to it yet, and the version of the peer replaces it.
func (m *merging) loseStray(in Row) error {
	stray, ok, err := m.tx.Stray(in.Key)
	if err != nil || !ok || stray.Version.sameContents(in.Version) {
		return err
	}
	m.c.alert(AlertStray, m.from.name, Key{Table: in.Key.Table}, Stamp{Site: m.st.Site})
	m.c.out.Alerts[len(m.c.out.Alerts)-1].Count = 1
	stray.Version = doubtful(stray.Version, m.c.now, m.st.Site, max(m.st.Seq, 1))
	m.replaced()
	if err := m.c.distrustStrays(m.update); err != nil {
		return err
	}
	if err := m.readSite(); err != nil {
		return err
	}
	return m.lose(stray, nil, LostDamaged)
}

// forgets reports whether a version has no run of this copy any more, and the
// one that it replaces has an edit of this copy that some peer lacks. A push
// finds such an edit only by its run, so the edit needs a lost record instead.
func (m *merging) forgets(in, mine Version) (bool, error) {
	least := m.c.leastConfirmed()
	needed, err := m.c.replacedUnsent(m.tx, mine, least)
	if err != nil {
		return false, err
	}
	if own, err := m.c.isOwn(m.tx, mine.Site); err != nil {
		return false, err
	} else if !needed && (!own || mine.N <= least) {
		return false, nil
	}
	kept, err := m.c.replacedUnsent(m.tx, in, least)
	return !kept, err
}

// replaced notes that the next put takes contents away that nobody knew to be true.
func (m *merging) replaced() {
	seq := m.st.Seq + m.puts + 1
	m.then(func() { m.c.replaced = seq })
}

func (m *merging) put(r Row) error {
	m.touch(r.Key)
	m.puts++ // each Put takes the next counter
	seq := m.st.Seq + m.puts
	m.then(func() {
		m.c.foreignRow(m.from, r.Version.Site, seq)
		m.c.recount = m.c.recount || r.Version.Doubtful()
	})
	return m.tx.Put(r)
}

// lose records an edit that nobody will see in the table again. The record of
// a local one also goes to every peer, because the edit might never have left
// this node. So does the record of an edit that was built on a local one: a
// peer that has neither would know nothing of the local edit.
func (m *merging) lose(r Row, winner *Version, reason string) error {
	own, err := m.c.isOwn(m.tx, r.Version.Site)
	if err != nil {
		return err
	}
	send, err := m.c.replacedUnsent(m.tx, r.Version, m.c.leastConfirmed())
	if err != nil {
		return err
	}
	send = send || own
	record := LostRecord{Row: r, Day: m.c.today(), Reason: reason}
	if _, known := m.c.lost.day[r.Sum()]; known && !send {
		return nil
	}
	m.then(func() {
		m.c.noteLost(r.Sum(), record.Day, reason)
		if !own {
			m.c.foreignRecord(nil)
		}
		if send {
			m.c.created.append(record)
		}
		if reason != LostDamaged {
			m.c.lostAtPeer(m.c.goneWith(r.Key, r.Version, winner, m.st.Seq)...)
		}
	})
	return m.tx.AddLost(record)
}

// checkWentBack finds that the file of this copy went back in time: only this
// copy writes edits of its site, so no peer can have one that it does not. The
// stamp of a damaged row says nothing about that. The merge replaces the older
// row, and nothing shows it after that. So the new site goes with the same
// transaction.
func (m *merging) checkWentBack(in Row, mine Change, ok bool) error {
	st := m.st
	back := in.Version.Site == st.Site && (!ok || !mine.broken() && !mine.Version.Doubtful() && mine.Version.Stamp.before(in.Version.Stamp))
	for _, r := range in.Version.Past {
		back = back || r.Site == st.Site && r.Through > st.Seq
	}
	if !back && (in.Version.Site != st.Site || in.Version.N <= st.Seq) {
		return nil
	}
	m.c.alert(AlertWentBack, m.from.name, in.Key, in.Version.Stamp)
	if err := m.c.distrust(m.update); err != nil {
		return err
	}
	return m.readSite()
}

func (s Stamp) before(o Stamp) bool {
	return cmp.Or(cmp.Compare(s.At, o.At), cmp.Compare(s.Site, o.Site), cmp.Compare(s.N, o.N)) < 0
}
