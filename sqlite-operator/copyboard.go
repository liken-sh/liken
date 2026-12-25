package main

import (
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	// measureEach is the least time between two readings of the counts.
	measureEach = time.Second
	drainEach   = 50 * time.Millisecond
)

// show puts the state on the board, and the counts when they are old.
func (l *live) show() error {
	ready, reason, message := l.readiness()
	l.ready = ready
	if ready && !l.wants.facts.Filled {
		if err := l.d.mark(func(f *facts) { f.Filled = true }); err != nil {
			return err
		}
		l.wants.facts.Filled = true
	}
	catching, needSchema := l.catching.late()
	schema := l.gate.Schema().Text
	now := l.d.board.read()
	was := now
	now.open, now.failure, now.damaged, now.waits = true, "", "", ""
	now.schema, now.ready, now.reason, now.message = schema, ready, reason, message
	now.behind = l.catching.behind()
	now.doubtful = l.copy.Doubtful()
	now.filled, now.mounted, now.unknown = l.wants.facts.Filled, l.wants.mounted, l.copy.Unknown()
	changed := now.open != was.open || now.schema != was.schema || now.ready != was.ready || now.behind != was.behind || now.reason != was.reason ||
		now.filled != was.filled || now.mounted != was.mounted || now.unknown != was.unknown || !maps.Equal(now.doubtful, was.doubtful) || !slices.Equal(catching, was.catching) || !slices.Equal(needSchema, was.needSchema)
	now.catching, now.needSchema = catching, needSchema
	if l.dirty && !time.Now().Before(l.measureAt) {
		if err := l.measure(&now); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		l.d.board.update(func(s *shown) {
			now.refused, now.disk = s.refused, s.disk // Others change these.
			*s = now
		})
		nudge(l.d.publish)
	}
	return nil
}

// measure reads the counts that need the rows. When more changes come, the
// next reading is due after a pause.
func (l *live) measure(s *shown) (err error) {
	began := time.Now()
	if s.unsent, err = l.copy.Unsent(); err != nil {
		return err
	}
	contents, elsewhere, err := l.copy.HeldElsewhere()
	if err != nil {
		return err
	}
	if elsewhere {
		l.remember(contents)
	}
	// The next write of a pod could make it wrong before a person reads it.
	s.safe, s.safeAt = elsewhere && !l.wants.mounted, began
	if l.d.undecided() {
		nudge(l.d.agent.cluster.wake)
	}
	evictable, err := l.copy.SafeToEvict()
	if err != nil {
		return err
	}
	if evictable {
		l.evictableAt = began
	}
	if l.closedPeer() {
		l.evictableAt = time.Time{} // This is no moment between an edit and its confirmation.
	}
	s.evictable = evictable || began.Sub(l.evictableAt) < l.d.agent.cfg.Pace.Evictable
	for table, rows := range l.spoiled {
		l.d.warn("DamagedRowsFound", fmt.Sprintf("The table %q had damaged rows: %d. The agent compares with the other nodes, and takes the contents of a node that has them. The condition Damaged is True while a row has none. The log of the agent names each row", table, rows))
	}
	clear(l.spoiled)
	s.lost, s.measured = l.copy.LostRecords(), true
	s.compared, s.complete, s.known = map[string]comparison{}, maps.Clone(l.complete), map[string]time.Time{}
	for peer := range l.wants.facts.Peers {
		if l.d.known[peer].IsZero() {
			l.d.known[peer] = time.Now()
		}
		s.known[peer] = l.d.known[peer]
		if c, done := l.compared[peer]; done {
			s.compared[peer] = c
		}
	}
	maps.DeleteFunc(l.d.known, func(peer string, _ time.Time) bool { _, listed := l.wants.facts.Peers[peer]; return !listed })
	l.d.agent.metrics.count(l.d, l.gate)
	pause := measureEach
	if len(l.drains) > 0 {
		pause = drainEach
		if s.unsent.Count == 0 {
			for _, drain := range l.drains {
				close(drain)
			}
			l.drains = nil
		}
	}
	l.measureAt = time.Now().Add(max(pause, workShare*time.Since(began)))
	l.dirty = s.evictable && !evictable // Look again until the time is over.
	return nil
}

// closedPeer reports whether a durable node is there and its copy is closed.
func (l *live) closedPeer() bool {
	for peer, durable := range l.wants.facts.Peers {
		if durable && l.wants.links[peer].closed {
			return true
		}
	}
	return false
}

// readiness says whether a program can expect the data here. It needs one
// comparison since the file was opened: with another durable copy, or with
// every copy when there is no other durable one.
func (l *live) readiness() (ready bool, reason, message string) {
	if l.wants.gone {
		return false, databaseGone, databaseGoneMessage
	}
	if l.wants.facts.Schema == "" {
		return false, "NoAcceptedSchema", "No accepted schema of the Database is known here"
	}
	if l.refused != "" {
		return false, "SchemaRefused", "The copy cannot take the accepted schema"
	}
	if l.copy.Unknown() > 0 {
		return false, "WaitingForSchema", "Rows of other nodes wait for a schema that has their table and their columns"
	}
	if l.ready {
		return true, "Compared", "The copy compared its rows with the other copies"
	}
	if !l.wants.facts.Registered {
		return false, "NoDatabaseCopy", "The copy waits for its DatabaseCopy. It exchanges no rows before the API server has it"
	}
	durable, missing, comparing := false, false, false
	for peer, isDurable := range l.wants.facts.Peers {
		_, done := l.compared[peer]
		if isDurable && done {
			return true, "Compared", "The copy compared its rows with a durable copy"
		}
		durable = durable || isDurable
		missing = missing || !done
		if _, up := l.linked[peer]; up && !done {
			comparing = true
		}
	}
	// Nodes that are away hold it up, or a new copy sees no other one.
	strangers, counted := l.wants.strangers(time.Time{}), !l.wants.census.IsZero()
	if !counted && !comparing && (missing || len(strangers) > 0 || !l.wants.facts.Filled) {
		l.d.askCensus(time.Time{})
	}
	if durable {
		return false, "Filling", "The copy waits for a comparison with a durable copy"
	}
	if missing || len(strangers) > 0 || !counted && !l.wants.facts.Filled {
		return false, "Filling", "The copy waits for a comparison with every other copy"
	}
	return true, "Compared", "The copy compared its rows with every other copy"
}
