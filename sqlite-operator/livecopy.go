package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/peers"
	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
	"github.com/liken-sh/liken/sqlite-operator/watchdir"
)

// live is a copy while its store is open. Only the goroutine of the copy
// uses it. Each turn handles what arrived, and then lets everything out
// after one sync.
type live struct {
	d     *database
	gate  *gate
	copy  *replica.Copy
	clock *clock
	wants *wants

	commits   <-chan store.Commit
	stopWatch context.CancelFunc
	release   context.CancelFunc // of the context that the store has
	notes     []note

	linked   map[string]link      // the links that the logic knows
	begun    map[string]time.Time // when a comparison with a peer was last asked for
	compared map[string]comparison
	complete map[string]time.Time
	spoiled  map[string]int // the rows of each table that were found damaged, for one Event
	catching *catching
	filling  filling
	opening  opening
	drains   []chan struct{} // closed when nothing is unsent

	held      []heldPush
	heldBytes int
	mergeAt   time.Time
	lastMerge time.Time

	sends    []replica.Send
	answers  []replica.Answer
	recorded int64

	compareAt, scrubAt, measureAt, stopBy time.Time
	evictableAt                           time.Time // when the copy could be away
	heldAt, heldSince                     time.Time // when upkeep.Held and Reached go to the disk
	restAt                                time.Time // zero while the copy rests

	removalAsked int64 // when the copy began to ask whether it can go. See copyremoval.go.

	check   *indexCheck // nil when none runs
	checkAt time.Time

	reread  reread
	refused string // the accepted schema that this copy cannot apply
	dirty   bool   // the counts on the board are old
	ready   bool
}

// note is when the agent noticed a commit.
type note struct {
	seq int64
	at  time.Time
}

type heldPush struct {
	from string
	push replica.Message
}

const (
	turnMessages = 64
	// heldLimit is how much waits for a merge before the second ends.
	heldLimit = 256 << 10
	scrubRows = 256
	// workShare keeps a work that nobody waits for to a twentieth of the
	// time.
	workShare = 20
)

func (l *live) watch() (<-chan store.Commit, error) {
	ctx, cancel := context.WithCancel(l.d.ctx)
	l.stopWatch = cancel
	commits, err := l.gate.Watch(ctx)
	if err != nil {
		cancel()
	}
	return commits, watchdir.Explain(err)
}

func (l *live) unwatch() error {
	l.stopWatch()
	for range l.commits { // It closes when the watch is gone.
	}
	return nil
}

func (l *live) close() error {
	l.unwatch()
	l.endCheck()
	l.endReread()
	defer l.release()
	return l.gate.Close()
}

// loop runs until the agent stops, or until an error after which the store
// has to be opened again.
func (l *live) loop() error {
	d := l.d
	now := time.Now()
	l.compareAt = now.Add(d.agent.cfg.Pace.Compare)
	l.scrubAt = now.Add(d.agent.cfg.Pace.ScrubEach)
	l.nextCheck(now)
	l.nextReread(now)
	l.dirty = true
	for {
		w := d.box.take(turnMessages)
		if w.end >= retireNow {
			return nil
		}
		busy, err := l.turn(w)
		if err != nil {
			return err
		}
		if w.end == stopNow {
			if done, err := l.stopping(); done || err != nil {
				return err
			}
		}
		if busy || w.more {
			continue
		}
		if err := l.idle(); err != nil {
			return err
		}
	}
}

// stopping reports whether nothing is left to send, or the time for it is
// over.
func (l *live) stopping() (bool, error) {
	if l.stopBy.IsZero() {
		l.stopBy = time.Now().Add(l.d.agent.cfg.Pace.Drain)
	}
	if time.Now().Before(l.stopBy) && len(l.linked) > 0 {
		if unsent, err := l.copy.Unsent(); err != nil || unsent.Count > 0 {
			return false, err
		}
	}
	l.saveHeld(l.heldAt)
	return true, l.gate.Store.Sync()
}

// idle waits for the next event or the next deadline.
func (l *live) idle() error {
	next := l.compareAt
	due := []time.Time{l.mergeAt, l.scrubAt, l.checkAt, l.reread.at, l.stopBy, l.restAt, l.gate.restAt, l.gate.emptyDue(), l.heldAt, l.catching.next()}
	if l.dirty {
		due = append(due, l.measureAt)
	}
	for _, at := range due {
		if !at.IsZero() && at.Before(next) {
			next = at
		}
	}
	wait := time.Until(next)
	if l.copy != nil {
		if due := l.copy.Deadline(); due != 0 {
			wait = min(wait, time.Duration(due-l.clock.last)*time.Millisecond)
		}
	}
	timer := time.NewTimer(max(0, wait))
	defer timer.Stop()
	select {
	case <-l.d.box.wake:
	case <-timer.C:
	case commit, ok := <-l.commits:
		return l.committed(commit, ok)
	case r := <-l.checkDone():
		return l.checked(r)
	case r := <-l.gate.emptying:
		return l.emptied(r)
	case r := <-l.reread.done:
		return l.wasReread(r)
	}
	return nil
}

// emptied takes the result of a try to empty the log. A person sees when the programs
// waited for longer than usual.
func (l *live) emptied(e emptied) error {
	if e.Size > l.gate.limits.Large && e.Held > 0 {
		l.d.log.Warn("The log got too large beside programs that read without a pause or write faster than the disk, so the programs had to wait longer while the agent emptied it", "bytes", e.Size, "waited", e.Held, "emptied", e.Done)
	}
	l.gate.emptied(e)
	l.d.noteDiskError(e.err)
	if errors.Is(e.err, store.ErrDamaged) || errors.Is(e.err, store.ErrReplaced) || isDiskError(e.err) || l.d.agent.space.isFull(e.err) {
		return e.err
	}
	if e.err != nil {
		// The connection of the try is its own, so this says nothing about the copy.
		l.d.log.Warn("The agent could not empty the log, and tries again", "bytes", e.Size, "error", e.err)
	}
	return nil
}

// committed notes the commit of a program. The next turn reads it.
func (l *live) committed(c store.Commit, ok bool) error {
	if !ok {
		return errors.New("the watch of the log ended")
	}
	if c.Err != nil {
		return c.Err
	}
	l.notes = append(l.notes, note{c.Seq, time.Now()})
	if len(l.notes) > 256 {
		l.notes = slices.Clone(l.notes[128:])
	}
	if l.copy == nil {
		return nil
	}
	return l.event(l.copy.Wake(l.clock.now()))
}

func (l *live) turn(w work) (busy bool, err error) {
	l.d.agent.turns.Add(1)
	// Somebody waits for each of these, also when the copy has to open again.
	asks := w.asks
	defer func() { l.d.box.putBack(asks) }()
	if w.wants != nil {
		if err := l.adopt(w.wants); err != nil {
			return false, err
		}
	}
	if l.copy == nil {
		return false, errors.New("the copy has no facts") // begin always asks for them
	}
	for len(asks) > 0 {
		ask := asks[0]
		asks = asks[1:]
		if err := ask(l); err != nil {
			return false, err
		}
	}
	if err := l.d.hub.serve(l); err != nil {
		return false, err
	}
	select {
	case commit, ok := <-l.commits:
		if err := l.committed(commit, ok); err != nil {
			return false, err
		}
	default:
	}
	if err := l.watchCheck(); err != nil {
		return false, err
	}
	select {
	case r := <-l.gate.emptying:
		if err := l.emptied(r); err != nil {
			return false, err
		}
	default:
	}
	if at := l.gate.emptyDue(); !at.IsZero() && !time.Now().Before(at) {
		if err := l.gate.emptyLog(time.Now()); err != nil {
			return false, err
		}
	}
	for _, in := range w.in {
		if err := l.receive(in); err != nil {
			return false, err
		}
	}
	now := time.Now()
	if len(l.held) > 0 && !now.Before(l.mergeAt) {
		if err := l.merge(); err != nil {
			return false, err
		}
	}
	at := l.clock.now()
	if due := l.copy.Deadline(); due != 0 && due <= at {
		if err := l.event(l.copy.Tick(at)); err != nil {
			return false, err
		}
	}
	if !now.Before(l.compareAt) {
		if err := l.backstop(now); err != nil {
			return false, err
		}
	}
	if !now.Before(l.scrubAt) && len(w.in) == 0 {
		if err := l.scrub(now); err != nil {
			return false, err
		}
	}
	if !l.checkAt.IsZero() && !now.Before(l.checkAt) {
		l.startCheck(now)
	}
	if !l.reread.at.IsZero() && !now.Before(l.reread.at) {
		l.startReread(now)
	}
	if err := l.flush(); err != nil {
		return false, err
	}
	if err := l.catching.step(); err != nil {
		return false, err
	}
	if err := l.flush(); err != nil {
		return false, err
	}
	if err := l.show(); err != nil {
		return false, err
	}
	l.logOpening()
	l.saveHeld(now)
	if err := l.rest(); err != nil {
		return false, err
	}
	due := l.copy.Deadline()
	return due != 0 && due <= l.clock.last, nil
}

// rest gives back memory when nothing happened for a while. Each event sets the
// time for it once, so a copy that rests wakes for nothing.
func (l *live) rest() error {
	now, pace := time.Now(), l.d.agent.cfg.Pace
	if err := l.gate.rest(now, pace.Close); err != nil {
		return err
	}
	if l.restAt.IsZero() || now.Before(l.restAt) {
		return nil
	}
	l.restAt = time.Time{}
	if due := l.copy.Deadline(); due != 0 && due-l.clock.last < pace.Rest.Milliseconds() {
		return nil // Its Tick is an event, and sets the time again.
	}
	l.copy.Rest()
	return nil
}

func (l *live) compareAll() error {
	for peer := range l.linked {
		if err := l.compare(peer); err != nil {
			return err
		}
	}
	return nil
}

func (l *live) compare(peer string) error {
	l.begun[peer] = time.Now()
	return l.event(l.copy.Compare(l.clock.now(), peer))
}

// backstop compares with one peer, the one whose turn was the longest ago,
// so each peer has its turn once in a period and never all at once. It
// recovers from what has no event: a row that a peer refused while the row
// was damaged there, and a commit that the watch of the log did not report.
func (l *live) backstop(now time.Time) error {
	l.compareAt = now.Add(l.d.agent.cfg.Pace.Compare / time.Duration(max(1, len(l.linked))))
	// The store reads the counter after each commit, also after one that changed no
	// replicated row, and reports nothing then.
	l.gate.used = true
	if len(l.linked) == 0 {
		return nil
	}
	return l.compare(slices.MinFunc(slices.Sorted(maps.Keys(l.linked)), func(a, b string) int { return l.begun[a].Compare(l.begun[b]) }))
}

func (l *live) scrub(now time.Time) error {
	out, whole, err := l.copy.Scrub(l.clock.now(), scrubRows)
	// Large rows take longer, so a scrub never uses more than its share.
	pause := max(l.d.agent.cfg.Pace.ScrubEach, workShare*time.Since(now))
	if whole {
		pause = l.d.agent.cfg.Pace.ScrubAgain
	}
	l.scrubAt = time.Now().Add(pause)
	// A scrub takes hours in a large copy, and needs none of the memory.
	restAt := l.restAt
	err = l.event(out, err)
	if out.Changed == nil {
		l.restAt = restAt
	}
	return err
}

// receive takes one message of a peer. A push whose program does not wait
// can be collected, so that one second has one sync.
func (l *live) receive(in inbound) error {
	if !l.wants.facts.Registered {
		// It came before the links ended. The next link compares.
		l.d.agent.metrics.drop("NoDatabaseCopy")
		return nil
	}
	m, err := replica.Decode(in.body)
	if err != nil {
		l.d.agent.metrics.drop("Invalid")
		l.d.log.Error("Dropping a message", "peer", in.from, "error", err)
		return nil
	}
	switch body := m.Body.(type) {
	case replica.Receipt:
	case replica.Push:
		l.held = append(l.held, heldPush{in.from, m})
		l.heldBytes += len(in.body)
		now := time.Now()
		if due := l.lastMerge.Add(l.d.agent.cfg.Pace.Collect); !body.Waited && l.heldBytes < heldLimit && now.Before(due) {
			l.mergeAt = due
			return nil
		}
		return l.merge()
	default:
		// The answer must include every push that came before the question.
		if err := l.merge(); err != nil {
			return err
		}
	}
	return l.deliver(in.from, m)
}

func (l *live) merge() error {
	held := l.held
	if len(held) == 0 {
		return nil
	}
	l.held, l.heldBytes, l.mergeAt, l.lastMerge = nil, 0, time.Time{}, time.Now()
	for _, h := range held {
		if err := l.deliver(h.from, h.push); err != nil {
			return err
		}
	}
	return nil
}

func (l *live) deliver(from string, m replica.Message) error {
	l.dirty = true
	rows := 0
	switch body := m.Body.(type) {
	case replica.Push:
		rows = len(body.Rows)
	case replica.TellRows:
		rows = len(body.Rows)
	}
	l.d.agent.metrics.rows(l.d, "received", rows)
	out, err := l.copy.Receive(l.clock.now(), from, m)
	if errors.Is(err, replica.ErrProtocol) {
		l.d.agent.metrics.drop("OtherProtocol")
		return nil
	}
	return l.event(out, err)
}

// event keeps what the logic wants to send until the next flush.
func (l *live) event(out replica.Output, err error) error {
	if err != nil {
		return err
	}
	l.restAt = time.Now().Add(l.d.agent.cfg.Pace.Rest)
	l.d.agent.metrics.lostEdits(l.d, out.Lost)
	if out.Unsealed != nil {
		// A checksum goes from the list only when the file has it on the disk. The core
		// asked for that, and the gate puts a sync off. After an error, nothing of this
		// flush leaves, because the copy opens again.
		if err := l.sync(); err != nil {
			return err
		}
		if err := l.d.agent.state.saveUnsealed(l.d.uid, *out.Unsealed); err != nil {
			return err
		}
	}
	l.sends = append(l.sends, out.Sends...)
	l.answers = append(l.answers, out.Answers...)
	for _, c := range out.Compared {
		l.compared[c.Peer] = comparison{at: time.Now(), begun: c.Begun, rows: c.Rows, complete: c.Complete, given: c.Given}
		if c.Complete {
			l.complete[c.Peer] = time.Now()
		}
		l.catching.compared(c)
	}
	if out.Changed != nil && out.Changed.Site != l.d.saved.Site {
		// The core takes a new site after some repairs. An older image of the file
		// does not know it, so it goes to the disk before anything goes out.
		if err := l.saveSite(out.Changed.Site); err != nil {
			return err
		}
	}
	if out.NotWhole { // Not each such event has an alert.
		if err := l.lost(); err != nil {
			return err
		}
	}
	if len(out.Compared) > 0 && l.d.undecided() {
		nudge(l.d.agent.cluster.wake) // The copy can go now, and the next count can be far off.
	}
	if len(out.Compared) > 0 || out.Changed != nil || len(out.Alerts) > 0 || len(out.Lost) > 0 {
		l.dirty = true
	}
	if out.Changed != nil {
		l.d.hub.change(out.Changed.Seq, out.Changed.Site)
	}
	for _, alert := range out.Alerts {
		if err := l.alert(alert); err != nil {
			return err
		}
	}
	return nil
}

func (l *live) alert(a replica.Alert) error {
	l.d.agent.metrics.alert(l.d, string(a.Kind))
	switch a.Kind {
	case replica.AlertWentBack:
		// The copy took a new site already.
		if err := l.lost(); err != nil {
			return err
		}
		message := "The node " + a.Peer + " has edits of this copy that the copy lacks, so its file is an older one. The copy has a new site"
		if a.Peer == "" { // The copy noticed it itself.
			message = "The copy lacks a row that it had. The disk can have lost it, or the file is an older one. The copy has a new site, and asks the other nodes for the row. Check the disk of the node"
		}
		l.d.warn("WentBack", message)
	case replica.AlertDoubtful:
		l.d.agent.metrics.spoiled(l.d)
		l.spoiled[a.Key.Table]++
		if err := l.lost(); err != nil {
			return err
		}
	case replica.AlertSameStamp:
		l.d.warn("SameStamp", fmt.Sprintf("Two versions of the row %s of the table %q have the same stamp, because a file went back in time. The one that lost is in the lost records", keyText(a.Key), a.Key.Table))
	case replica.AlertUnchecked:
		if a.Key.Table == "" {
			break // No row needed the lost list. The Event ChecksumsLost has said that it is lost.
		}
		l.d.warn("UncheckedRows", fmt.Sprintf("Rows of the table %q without a checksum when the agent lost its list of them: %d. The copy goes on with them as they are, and sends them to the other nodes. Nobody would notice if they are damaged", a.Key.Table, a.Count))
	case replica.AlertTooLarge:
		l.d.warn("RowTooLarge", fmt.Sprintf("The row %s of the table %q is too large to leave this node", keyText(a.Key), a.Key.Table))
	case replica.AlertFuture:
		l.d.warn("FutureStamp", fmt.Sprintf("The row %s of the table %q has a time more than a day ahead. Check the clock of the node that wrote it", keyText(a.Key), a.Key.Table))
	case replica.AlertStray:
		l.d.warn("WrittenWithoutTriggers", fmt.Sprintf("The table %q had rows that no trigger saw: %d. A program wrote them with its triggers off, or the key of a row was damaged. Every node gets them, and the condition Damaged is True until an edit replaces them", a.Key.Table, a.Count))
		// The disk can have lost the edit that was there before.
		if err := l.lost(); err != nil {
			return err
		}
	case replica.AlertDamagedLost:
		l.d.warn("LostRecordDamaged", fmt.Sprintf("A lost record of the table %q was damaged. A node that also has the record sends it again. Until then, a row with the reason LostUnreadable is in its place. If no node has the record, nobody can read the lost edit any more", a.Key.Table))
	case replica.AlertSite, replica.AlertDamaged:
		// The copy repaired this itself, and no row is lost. A person has nothing to
		// do, so this is only in the metric and the log.
	}
	l.d.log.Warn("The copy has an alert", "kind", a.Kind, "peer", a.Peer, "table", a.Key.Table, "key", keyText(a.Key), "count", a.Count, "site", a.Site)
	return nil
}

func (l *live) state() (state replica.State, err error) {
	return state, l.gate.View(func(tx replica.Tx) (err error) { state, err = tx.State(); return err })
}

// agreeWithFile ends the mark of the agent when the file does not have the one of the
// core any more.
func (l *live) agreeWithFile() error {
	state, err := l.state()
	if err != nil || state.Whole {
		return err
	}
	return l.lost()
}

// lost runs when the copy can lack an edit that it had. It has to catch up again
// before it counts for another copy or for itself.
func (l *live) lost() error {
	l.catching.lost()
	if !l.wants.facts.Whole {
		return nil
	}
	l.wants.facts.Whole = false
	return l.d.mark(func(f *facts) { f.Whole = false })
}

// saveSite syncs the file first. After a power cut, a file that does not know the saved
// site is an older one.
func (l *live) saveSite(site int64) error {
	if err := l.gate.Store.Sync(); err != nil {
		return err
	}
	return l.d.mark(func(f *facts) { f.Site = site })
}

// flush lets the messages and the answers out. Before that, the copy is on
// the disk and /run has its counter, so a file that goes back is noticed.
func (l *live) flush() error {
	for len(l.sends) > 0 || len(l.answers) > 0 {
		state, err := l.state()
		if err != nil {
			return err
		}
		if err := l.sync(); err != nil {
			return err
		}
		if state.Seq > l.recorded {
			if err := l.d.recorded().Write(state.Seq); err != nil {
				return err
			}
			l.recorded = state.Seq
			l.noteReached(state.Seq)
		}
		sends, answers := l.sends, l.answers
		l.sends, l.answers = nil, nil
		for _, answer := range answers {
			l.answer(answer)
		}
		overflowed := map[string]bool{}
		for _, s := range sends {
			if !overflowed[s.Peer] && !l.send(s) {
				overflowed[s.Peer] = true
			}
		}
		for peer := range overflowed {
			if err := l.event(l.copy.Overflowed(l.clock.now(), peer)); err != nil {
				return err
			}
		}
	}
	return nil
}

// sync puts on the disk what the logic says about this copy.
func (l *live) sync() error {
	if !l.gate.unsynced {
		return nil
	}
	if err := l.gate.Store.Sync(); err != nil {
		return err
	}
	l.gate.unsynced = false
	return nil
}

func (l *live) send(s replica.Send) bool {
	rows := 0
	switch body := s.Message.Body.(type) {
	case replica.Push:
		rows = len(body.Rows)
	case replica.TellRows:
		rows = len(body.Rows)
	}
	body := envelope(l.d.uid, s.Message.Encode())
	if !l.d.agent.mesh.Send(s.Peer, peers.Message{Flow: l.d.uid.String(), Body: body, Bulk: s.Bulk}) {
		l.d.agent.metrics.drop("QueueFull")
		return false
	}
	l.d.agent.metrics.rows(l.d, "sent", rows)
	return true
}

// noCopies is more durable copies than a cluster has. A copy whose Database
// nobody has seen must not call a write safe.
const noCopies = math.MaxInt32

// adopt brings the logic to the present facts.
func (l *live) adopt(w *wants) error {
	if err := l.d.save(w.facts); err != nil {
		return err
	}
	if l.d.unread && w.facts.Name != "" {
		l.d.unread = false
		l.d.warn("SavedFactsUnreadable", "The agent could not read what it had saved about the copy. The rows are not affected. The copy counts as not whole until it has compared with the other nodes")
	}
	was := l.wants
	l.wants = w
	config := replica.Config{Copies: w.facts.Copies, Durable: w.facts.Durable, Registered: w.facts.Registered, NewSite: store.NewSite}
	if config.Copies == 0 {
		config.Copies = noCopies
	}
	applied, err := l.schema(w.facts.Schema)
	if err != nil {
		return err
	}
	// With another schema the logic starts again too. It counts the rows that
	// wait for a schema for each peer until the next comparison with it, and
	// a peer that is gone for good has none.
	if applied || was == nil || was.facts.Copies != w.facts.Copies || was.facts.Durable != w.facts.Durable {
		if err := l.logic(config); err != nil {
			return err
		}
		was = nil
	}
	if was != nil && was.facts.Registered != w.facts.Registered {
		if err := l.event(l.copy.SetRegistered(l.clock.now(), w.facts.Registered)); err != nil {
			return err
		}
	}
	if was == nil || !mapsEqual(was.facts.Peers, w.facts.Peers) {
		var list []replica.Peer
		for name, durable := range w.facts.Peers {
			list = append(list, replica.Peer{Name: name, Durable: durable})
		}
		if err := l.event(l.copy.SetPeers(l.clock.now(), list)); err != nil {
			return err
		}
	}
	l.catching.adopt(w)
	if err := l.link(w.links); err != nil {
		return err
	}
	l.dirty = true
	return nil
}

func mapsEqual(a, b map[string]bool) bool {
	return facts{Peers: a}.same(facts{Peers: b})
}

// logic starts the logic, which has its configuration for life. The waits of
// the programs go on.
func (l *live) logic(config replica.Config) (err error) {
	l.held, l.heldBytes, l.mergeAt = nil, 0, time.Time{}
	l.sends = nil
	if config.Unsealed, config.UnsealedLost, err = l.d.unsealed(); err != nil {
		return err
	}
	if l.copy, err = replica.Open(l.gate, session(), config); err != nil {
		return err
	}
	l.restAt = time.Now().Add(l.d.agent.cfg.Pace.Rest) // Open filled the memory.
	clear(l.linked)
	l.catching.retry()
	state, err := l.state()
	if err != nil {
		return err
	}
	if state.Site != l.d.saved.Site { // Salvage can change it, as an event can.
		if err := l.saveSite(state.Site); err != nil {
			return err
		}
	}
	if l.wants.facts.Whole { // The agent can have ended between the two marks.
		if err := l.agreeWithFile(); err != nil {
			return err
		}
	}
	l.d.hub.change(state.Seq, state.Site)
	for id, w := range l.d.waits {
		if err := l.event(l.copy.Wait(l.clock.now(), id, w.site, w.from, w.through)); err != nil {
			return err
		}
	}
	return nil
}

func (l *live) link(links map[string]link) error {
	for peer, had := range l.linked {
		if !links[peer].up {
			delete(l.linked, peer)
			if had.durable {
				// SafeToEvict can end with it, and this is no moment between an edit and its
				// confirmation. So the next count comes at once, and nothing hides its answer.
				l.evictableAt, l.measureAt = time.Time{}, time.Time{}
			}
			if err := l.event(l.copy.Disconnected(l.clock.now(), peer)); err != nil {
				return err
			}
		}
	}
	for peer, k := range links {
		had, linked := l.linked[peer]
		if !k.up {
			continue
		}
		l.linked[peer] = k
		if linked && had.id == k.id {
			if had.schema != k.schema {
				// It can take the rows now that it refused before.
				if err := l.compare(peer); err != nil {
					return err
				}
			}
			continue
		}
		l.begun[peer] = time.Now()
		l.catching.connected(peer)
		if err := l.event(l.copy.Connected(l.clock.now(), peer)); err != nil {
			return err
		}
	}
	return nil
}

// schema brings the copy to the accepted schema. A copy that cannot take it
// stays open with the one it has.
func (l *live) schema(text string) (applied bool, err error) {
	if text == "" || text == l.refused {
		return false, nil
	}
	if text == l.gate.Schema().Text {
		l.accept()
		return false, nil
	}
	next, err := store.ReadSchema(l.d.ctx, text)
	if err == nil {
		_, err = store.Compare(l.d.ctx, l.gate.Schema(), next)
	}
	if l.d.ctx.Err() != nil {
		return false, l.d.ctx.Err()
	}
	if err != nil {
		// This includes store.ErrMemory. The check of a schema has its own limit
		// of the memory, so another try would end in the same way.
		l.refused = text
		l.d.board.update(func(s *shown) { s.refused = err.Error() })
		l.d.warn("SchemaRefused", "The copy keeps its schema: "+err.Error())
		return false, nil
	}
	if err := l.gate.Apply(l.d.ctx, next); err != nil {
		return false, err
	}
	l.d.uses(next)
	l.accept()
	return true, nil
}

// accept ends the refusal of an earlier schema. The board can have it from before
// the copy opened again.
func (l *live) accept() {
	l.refused = ""
	if l.d.board.read().refused != "" {
		l.d.board.update(func(s *shown) { s.refused = "" })
	}
}
