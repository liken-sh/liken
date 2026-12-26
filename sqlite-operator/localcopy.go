package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// database is one copy on this node, from its first mount to the end of its
// Database.
type database struct {
	agent  *nodeAgent
	uid    uid
	ctx    context.Context // outlives the stop of the agent
	facts  facts           // the lock of the agent guards it
	schema string          // and this: the checksum of the schema in use
	census census          // and this
	// The lock guards these too. See copyremoval.go.
	leaving    bool // the copy was asked whether it can go
	kept       keptCopy
	deleted    time.Time            // since when the copy decides whether it can go
	inVain     inVain               // see removalanswers.go
	mountAsked map[string]time.Time // when the agent answered a mount, by the UID of the pod
	hadPod     time.Time            // the last moment at which a pod could write. See podsofacopy.go.
	hidden     bool                 // the agent could not rule out a pod at its last look
	look       *time.Timer          // for the next look at a hidden pod
	recalled   bool                 // the agent has looked for an error of the disk in the object
	gone       bool                 // the Database is gone, and a pod has the copy. See strandedcopy.go.
	warned     map[string]bool      // the UIDs of the pods that know it
	claimed    *os.File             // the lock on the directory while it goes away
	box        *mailbox
	board      *board
	hub        *hub
	publish    chan struct{}
	log        *slog.Logger
	names      atomic.Pointer[names]
	safety     safetyNote // what the DatabaseCopy can say. See saidsafe.go.
	saved      facts      // only the goroutine of the copy uses the rest
	// The requests of the programs outlive a store that is opened again.
	waits    map[uint64]*waiting
	catchUps []*request
	clock    clock
	known    map[string]time.Time // since when, for each peer
	upkeep                        // what the agent saves about the file and its disk
	keeping  patience             // for a damaged file that cannot be read whole
	failed   int                  // how many tries to repair one failed for another reason
	unmended bool                 // whether the last try to open ended in the repair
	sooner   chan struct{}        // has a value when the next try should come now
	diskGood *time.Timer          // for the end of the condition DiskFailed
	reading  patience             // for one that cannot be read
	listing  patience             // for the list of checksums. See unsealedlist.go.
	readable map[string]bool      // the unread files whose every byte the disk gave
	doubted  time.Time            // when a second read found none of the damage that was reported
	unread   bool                 // the saved facts could not be read, and no Event says so yet
	isOpen   bool                 // what the other agents know. It needs the lock of the agent.
	pages    pages                // see pagesize.go. It needs the lock of the agent.
	own      ownLock
}

// shown is the state that others read.
type shown struct {
	open       bool // the copy has its site, and it is not damaged
	schema     string
	refused    string // why the accepted schema cannot be applied
	damaged    string // why a damaged file could not be repaired
	waits      string // why the copy stays closed until a person acts, as the reason of a condition
	failure    string // why the copy is not open, for another reason
	disk       diskError
	ready      bool
	behind     string // why a keeper is not ready although the copy is
	reason     string // why it is not ready
	message    string
	filled     bool
	mounted    bool
	hidden     bool      // a pod can have it, and the agent cannot see that
	safe       bool      // the disk of the copy can go
	safeAt     time.Time // when the count for that began
	unwanted   bool      // its DatabaseCopy was deleted before
	answers    answers   // of the durable peers since then
	asksAgain  time.Time // when the pause after too few answers ends, or zero
	evictable  bool      // the copy can be away, or it could moments ago
	unsent     replica.Unsent
	unknown    int
	doubtful   map[string]int64 // the rows of each table whose contents nobody can vouch for
	compared   map[string]comparison
	complete   map[string]time.Time // the last comparison that left out nothing
	known      map[string]time.Time
	catching   []string // the durable nodes that hold up a request for long
	away       []string // those of them that are not linked
	needSchema []string // those of them whose rows need another schema here
	lost       int
	measured   bool // whether the counts are there
	pageSize   int  // of the file
}

// comparison is the last finished one with a peer.
type comparison struct {
	at       time.Time
	begun    int64 // on the clock of the copy
	rows     int
	complete bool
	given    bool // the peer has everything that this copy had then
}

func newDatabase(ctx context.Context, a *nodeAgent, f facts) *database {
	d := &database{
		agent: a, uid: f.UID, ctx: ctx, facts: f.clone(), box: newMailbox(), board: newBoard(), publish: make(chan struct{}, 1), sooner: make(chan struct{}, 1),
		log: slog.With("databaseUID", f.UID.String()), waits: map[uint64]*waiting{}, mountAsked: map[string]time.Time{}, warned: map[string]bool{}, known: map[string]time.Time{}, upkeep: a.loadUpkeep(f), readable: map[string]bool{}, unread: f.unread,
	}
	d.hub = newHub(d)
	d.safety.saidSafe, d.safety.takeBack = a.state.readSaidSafe(f.UID), make(chan chan error)
	maps.Copy(d.mountAsked, d.safety.Asked) // The records of these can be on their way.
	return d
}

func (d *database) dir() string { return d.agent.state.copyDir(d.uid) }

func (d *database) stop()   { d.box.finish(stopNow) }
func (d *database) retire() { d.box.finish(retireNow) }

// names are the labels of the metrics.
type names struct{ namespace, name string }

// name needs the lock of the agent.
func (d *database) name() {
	if d.facts.Name != "" {
		d.names.Store(&names{d.facts.Namespace, d.facts.Name})
	}
}

// current gives the facts as the agent has them now.
func (d *database) current() facts {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	return d.facts.clone()
}

// mark changes the facts that only the copy knows, saves them, and tells the
// other agents. The disk has them first, so after a crash no agent believes
// more than the disk says.
func (d *database) mark(change func(*facts)) error {
	next := d.current()
	change(&next)
	if err := d.save(next); err != nil {
		return err
	}
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	change(&d.facts)
	d.agent.announce()
	d.agent.tell(d)
	return nil
}

func (d *database) save(f facts) error {
	if f.same(d.saved) {
		return nil
	}
	f.upkeep = d.upkeep
	if err := d.agent.state.save(f); err != nil {
		if isFull(err) {
			d.agent.space.release()
		}
		return err
	}
	d.saved = f.clone()
	return nil
}

const (
	firstRetry = 100 * time.Millisecond
	// lastRetry also is how long a copy stays closed after its disk works again or has
	// room again, because the kernel has no event for either.
	lastRetry = 30 * time.Second
	// lastWait is for a copy that waits for a person. The agent sees free space
	// earlier.
	lastWait = 10 * time.Minute
	healthy  = time.Minute
)

// run opens the copy again after every error, because the memory of a
// replica.Copy no longer matches the store then.
func (d *database) run() {
	reporting, reported := context.WithCancel(d.ctx)
	go d.report(reporting)
	defer reported()
	defer d.hub.close()
	d.showDiskError()
	defer d.forgetDiskError()
	retry := firstRetry
	for {
		began := time.Now()
		l, err := d.open()
		opened := err == nil
		if opened {
			d.setOpen(true)
			err = l.loop()
			if err != nil {
				d.setOpen(false) // before anything that takes time
			}
			if closing := l.close(); isDiskError(closing) {
				err = errors.Join(err, closing) // The kernel tells it only once.
			} else if closing != nil {
				d.log.Error("Closing a copy", "error", closing)
			}
			if !isFull(err) && !isDiskError(err) || time.Since(began) > healthy {
				d.failed = 0
			}
		}
		err = causeOfOpen(err)
		d.noteDiskError(err)
		if errors.Is(err, store.ErrDamaged) {
			// SQLite can open a file with damage inside it, so the next open
			// would not see this. It reads the file again before it repairs it.
			d.found(err, "")
		}
		how := d.box.ending()
		if (errors.Is(err, errReadable) || errors.Is(err, errOldPages)) && how == goOn {
			retry = firstRetry
			continue
		}
		if err == nil || how != goOn {
			if err != nil {
				d.log.Error("Stopping a copy that is not open", "error", err)
			}
			d.finish(how)
			return
		}
		if time.Since(began) > healthy {
			retry = firstRetry
		}
		pause, reason, message := retry, "NotOpen", "The copy is not open: "+err.Error()
		if lacksMemory(err) {
			// Each try reads the whole file, so the first one is not at once.
			pause, reason = max(retry, d.agent.cfg.Pace.Memory), "OutOfMemory"
			message = "SQLite ran out of memory. The file stays as it is, and the agent opens it again after a pause: " + err.Error()
		}
		if lacksDescriptors(err) {
			reason = "TooManyOpenFiles"
			message = "The agent or its node has as many open files as the limit allows. The file of the copy stays as it is, and the agent opens it again after a pause: " + err.Error()
		}
		if d.agent.space.isFull(err) {
			d.agent.space.release()
		}
		blocked, lacksRoom := d.blockedBy(err)
		if lacksRoom {
			pause = lastWait
		}
		d.log.Error("Opening a copy again after an error", "after", pause, "error", err)
		d.board.update(func(s *shown) {
			s.open, s.ready, s.safe, s.evictable, s.reason, s.message = false, false, false, false, reason, message
			s.failure = err.Error()
			if blocked != "" {
				s.waits = blocked
			}
		})
		nudge(d.publish)
		nudge(d.agent.cluster.wake) // It can have been asked whether it can go, and does not answer now.
		waits := (*waitsError)(nil)
		if errors.As(err, &waits) {
			d.waitForPlace(pause)
			retry = min(2*retry, lastWait)
			continue
		}
		if lacksRoom {
			d.box.idle(pause, d.sooner)
			retry = firstRetry
			continue
		}
		d.box.idle(pause, nil)
		if retry *= 2; opened {
			// Its conditions change at each try, because it can open and fails later.
			retry = min(retry, lastWait)
		} else {
			retry = min(retry, lastRetry)
		}
	}
}

// setOpen tells the other agents whether the copy takes and gives rows. Without that,
// they count a copy as linked while only its agent runs, and say that a node can go
// offline because this one has everything.
func (d *database) setOpen(open bool) {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	d.isOpen = open
	d.agent.announce()
}

// blockedBy is the condition that says why a healthy copy cannot open, when the disk is
// the reason and stays so. A copy can open on a full disk, and fails at the next row
// of a peer. So while the disk lacks room even for that, the next try waits for the
// look at the free space, which sends to sooner.
func (d *database) blockedBy(err error) (condition string, lacksRoom bool) {
	full := d.agent.space.isFull(err)
	// The file that was emptied is healthy. While it could not be emptied, cannotRepair
	// decides, and has counted this error.
	known := d.Finding != (finding{}) && (d.unmended || !d.Finding.Emptying)
	if known || !full && !isDiskError(err) {
		return "", false
	}
	if full && d.agent.space.makeRoom(noSpace, d.sooner) > 0 {
		return sqlite.DiskFull, true
	}
	if d.failed++; d.failed == 1 {
		return "", false
	}
	if full {
		return sqlite.DiskFull, false
	}
	return sqlite.DiskFailed, false
}

// lacksMemory reports whether the error says nothing about the file. When the
// store finds damage after it ran out of memory, the error has that too.
func lacksMemory(err error) bool {
	return errors.Is(err, store.ErrMemory) && !errors.Is(err, store.ErrDamaged)
}

func (b *mailbox) ending() ending {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.end
}

// idle waits before a retry, or until the agent stops. sooner ends the wait too.
func (b *mailbox) idle(limit time.Duration, sooner <-chan struct{}) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for b.ending() == goOn {
		select {
		case <-timer.C:
			nudge(b.wake) // it can have been for something else
			return
		case <-sooner:
			nudge(b.wake)
			return
		case <-b.wake:
		}
	}
}

func (d *database) finish(how ending) {
	defer d.claimed.Close() // nothing for a copy that stays
	d.board.update(func(s *shown) {
		s.open, s.ready, s.safe, s.evictable, s.failure = false, false, false, false, errStopping.Error()
	})
	why := "deleted"
	switch how {
	case retireNow:
	case removeNow:
		why = "removed"
	default:
		return
	}
	if err := d.agent.state.retire(d.uid, why, time.Now()); err != nil {
		d.log.Error("Retiring a copy", "error", err)
	}
	d.agent.forgetCounter(d.uid)
	d.agent.mu.Lock()
	delete(d.agent.removing, d.uid)
	d.agent.mu.Unlock()
	nudge(d.agent.retired)
}

// forgetCounter removes what the memory of the node knows about a copy that is
// gone. A new copy with the UID begins at zero.
func (a *nodeAgent) forgetCounter(u uid) {
	os.Remove(filepath.Join(a.cfg.RunDir, u.String()+".counter"))
	os.Remove(a.upkeepFile(u))
}

func (d *database) recorded() store.Recorded {
	return store.Recorded{Dir: d.agent.cfg.RunDir, Name: d.uid.String(), BootID: d.agent.cfg.BootID}
}

// inodeOf is 0 when there is no database, when something else is in the place of
// one of its files, and when nobody can tell.
func inodeOf(dir string) uint64 {
	files, _ := store.Look(dir)
	return files.Inode
}

// open brings up the store and the logic, and repairs a damaged file. The end
// of the agent stops it, because the check or the repair of a large file can
// take minutes. An open copy goes on until its edits are sent.
func (d *database) open() (*live, error) {
	ctx, cancel := context.WithCancel(d.ctx)
	detach := context.AfterFunc(d.box.ended, cancel)
	l, err := d.openOrRepair(ctx)
	// When the end arrives just before this, the copy is open and its store is
	// cancelled. Then its first turn fails or ends, and run closes it.
	detach()
	if err != nil {
		cancel()
		return nil, err
	}
	l.release = cancel
	return l, nil
}

func (d *database) openOrRepair(ctx context.Context) (*live, error) {
	d.unmended = false
	var st *store.Store
	if _, err := store.Look(d.dir()); errors.Is(err, os.ErrNotExist) {
		d.forget() // A person deleted the file.
	}
	back, err := "", d.Finding.err()
	if err == nil {
		st, back, err = d.openStore(ctx)
	}
	if errors.Is(err, store.ErrDamaged) {
		d.found(err, "")
		sure, failed := d.sure(ctx)
		if failed == nil && sure {
			failed = d.repair(ctx, err)
		}
		if failed != nil {
			d.unmended = true
			failed = d.cannotRepair(ctx, failed)
			waits := (*waitsError)(nil)
			if errors.As(failed, &waits) {
				d.board.update(func(s *shown) { s.damaged, s.waits = failed.Error(), waits.reason })
			} else if sure && !lacksMemory(failed) {
				d.board.update(func(s *shown) { s.damaged = failed.Error() })
			}
			return nil, failed
		}
		if !d.Finding.Emptying {
			d.forget()
		}
		// An agent that ended does not know whether it emptied the file, or whether
		// somebody put an older one there since. So the finding stays until openStore has
		// looked at the file.
		if st, back, err = d.openStore(ctx); err == nil {
			d.forget()
		}
	}
	if err != nil {
		return nil, err
	}
	l, err := d.begin(ctx, st, back)
	if err != nil {
		return nil, errors.Join(err, st.Close())
	}
	return l, nil
}

// The text of WentBack. A file that is gone counts as older than each other one.
const (
	olderFile = "The file is older than the last one here, so the copy has a new site. Edits that only the newer file had are lost"
	noFile    = "The files of the copy are gone. The copy fills from the other nodes under a new site. Edits that only the old files had are lost"

	olderDamagedFile = "The damaged file was older than the last one here, such as a file without its log. Edits that only the newer file had are lost"
)

// openStore opens the file. back is the text for a person when the file has less
// than the agent saw last.
func (d *database) openStore(ctx context.Context) (st *store.Store, back string, err error) {
	recorded, err := d.lastSeq()
	if err != nil {
		return nil, "", err
	}
	was, looked := store.Look(d.dir())
	f := d.current()
	alone, end := d.withoutPods(f.PageSize) // A mount fails until the end.
	defer end()
	o := store.Options{Dir: d.dir(), BootID: d.agent.cfg.BootID, Recorded: recorded, PageSize: f.PageSize, Alone: alone}
	if f.Schema != "" {
		// A new file needs a schema.
		o.Schema, err = store.ReadSchema(ctx, f.Schema)
	}
	if err == nil {
		st, err = store.Open(ctx, o)
	}
	noVerdict := errors.Is(err, store.ErrDamaged) || errors.Is(err, store.ErrBusy) || o.Schema != nil && errors.Is(err, store.ErrMemory)
	if err != nil && f.Schema != "" && !noVerdict {
		// The file can have a schema that the accepted one does not extend.
		// It opens with its own, and live.schema reports the refusal.
		o.Schema = nil
		var own error
		if st, own = store.Open(ctx, o); own == nil {
			err = nil
		}
	}
	if err != nil {
		return nil, "", err
	}
	// This is before the facts name the new file. An agent that ends in between takes it for
	// a restored one, and compares it with the peers again.
	if st.Converted() && f.Inode == was.Inode {
		f.Inode = inodeOf(d.dir())
	}
	d.sawPages(st)
	var state replica.State
	known := false
	if err := st.View(func(tx replica.Tx) (err error) {
		if state, err = tx.State(); err != nil {
			return err
		}
		known, err = tx.Own(f.Site)
		return err
	}); err != nil {
		return nil, "", errors.Join(err, st.Close())
	}
	stranger := !known && f.Site != 0
	// The rows that came back from a damaged log raise the counter of the copy, and edits
	// below it can be missing still. So this is the counter from before them.
	lacks := st.FoundCounter() < recorded
	if (lacks || !provesNothingMissing(st.Regained())) && (f.Filled || f.Whole) {
		// The next Open would find the higher counter, so nothing goes before this.
		if err := d.mark(func(f *facts) { f.Filled, f.Whole = false, false }); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
		f = d.current()
	}
	if stranger || lacks || d.Finding.Emptying {
		// The numbers on the list name edits of the other file. This is before the new
		// site, because the list must not be there when the core opens the file.
		if err := d.agent.state.saveUnsealed(d.uid, nil); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
	}
	if stranger {
		// It is another file, or an image from before the last site. The other nodes can
		// have later edits of the site that it has now, whatever its numbers say.
		if state, err = takeNewSite(st); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
	}
	// A damaged log explains why the file lacked edits, and the Event LogDamaged says so.
	if stranger || lacks && !logDamaged(st.Regained()) {
		back = olderFile
		if errors.Is(looked, os.ErrNotExist) {
			back = noFile
		}
	}
	if d.Finding.Emptying {
		// The agent emptied the file, which counts from zero then. The number goes before
		// the facts get the site, because the file would know it then, and look like an
		// older one after the next end of the agent.
		if !known {
			back = ""
		}
		if err := d.recorded().Write(0); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
	}
	// A file that somebody put here does not inherit what the last one had.
	files, err := store.Look(d.dir())
	if err != nil { // It does not say that the file is another one.
		return nil, "", errors.Join(err, st.Close())
	}
	if inode := files.Inode; f.Site != state.Site || f.Inode != inode || back != "" || st.Converted() {
		// The directory of a new copy has to be on the disk before the copy confirms an
		// edit of another node, and the site in the file before the facts name it.
		if err := errors.Join(syncDir(d.agent.state.copies()), st.Sync()); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
		same := f.Inode == inode && known && back == ""
		if err := d.mark(func(f *facts) {
			f.Inode, f.Site = inode, state.Site
			f.Filled, f.Whole = f.Filled && same, f.Whole && same
		}); err != nil {
			return nil, "", errors.Join(err, st.Close())
		}
	}
	d.restartReached(state.Seq)
	return st, back, nil
}

func takeNewSite(st *store.Store) (state replica.State, err error) {
	err = st.Update(func(tx replica.Tx) (err error) {
		if err := replica.Renew(tx, store.NewSite(), true); err != nil {
			return err
		}
		state, err = tx.State()
		return err
	})
	return state, err
}

func session() uint64 {
	var b [8]byte
	rand.Read(b[:]) // It never returns an error.
	return binary.BigEndian.Uint64(b[:])
}

// uses tells the other agents which schema the copy has.
func (d *database) uses(schema *store.Schema) {
	sum := sha256.Sum256([]byte(schema.Text))
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	d.schema = hex.EncodeToString(sum[:8])
	d.agent.announce()
	d.agent.tell(d)
}

// begin makes the logic for an open store.
func (d *database) begin(ctx context.Context, st *store.Store, back string) (*live, error) {
	// The programs can ask while the agent reads a damaged file.
	if err := d.hub.listen(); err != nil {
		return nil, fmt.Errorf("opening notify.sock: %w", err)
	}
	if err := d.regained(st.Regained()); err != nil {
		return nil, err
	}
	if err := d.salvage(ctx, st); err != nil {
		return nil, err
	}
	g := newGate(st, func(held time.Duration) { d.agent.metrics.held(d, held) }, func(logBytes int64) {
		d.log.Warn("The disk is slower than the programs that write, so they have to wait again and again while the agent empties the log", "bytes", logBytes)
	})
	l := &live{
		d: d, gate: g, clock: &d.clock, complete: map[string]time.Time{}, linked: map[string]link{}, begun: map[string]time.Time{}, compared: map[string]comparison{},
		spoiled: map[string]int{}, opening: opening{at: time.Now()},
	}
	l.catching = newCatching(l)
	var err error
	if l.commits, err = l.watch(); err != nil {
		return nil, err
	}
	d.uses(st.Schema())
	if back != "" {
		d.warn("WentBack", back)
	}
	if err := d.agent.cfg.step(ctx, "opened"); err != nil {
		return nil, err
	}
	// Until here, the next Open finds the same again.
	if err := st.Settled(); err != nil {
		return nil, fmt.Errorf("removing the logs that were read: %w", err)
	}
	return l, nil
}
