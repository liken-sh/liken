package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
	"github.com/liken-sh/liken/sqlite-operator/watchdir"
)

// repair replaces a file that SQLite cannot read with an empty one, in the
// same file, so a program that has it open goes on with the new contents.
//
// Its order survives a crash or an error at any place. The copy is marked as not
// filled and not whole. The damaged files are copied to kept/ under the name
// "unread", and then the file is emptied. When the copy opens, salvage reads
// every file with that name. The next try after an error reads the file again
// first, and does not repair one that is empty and healthy.
func (d *database) repair(ctx context.Context, cause error) error {
	f := d.current()
	d.log.Error("Repairing a damaged file", "error", cause)
	d.repairing()
	d.notWhole()
	if err := d.mark(func(f *facts) { f.Filled, f.Whole = false, false }); err != nil {
		return err
	}
	if err := d.agent.cfg.step(ctx, "marked"); err != nil {
		return err
	}
	if f.Schema == "" {
		return fmt.Errorf("%w: %w", errNoSchema, cause)
	}
	schema, err := store.ReadSchema(ctx, f.Schema)
	if err != nil {
		return err
	}
	// A program can still commit into the healthy part of the file. Refill adds that to
	// the copy of the file, so nothing may happen to the copy before. The log grows all
	// the while, so everything else is ready.
	from, done, err := d.empty(ctx, schema)
	if err != nil {
		return err
	}
	defer done()
	aside, err := d.setAside(ctx, d.keeping.over(d.agent.cfg.Pace.KeepDamaged))
	if err != nil {
		if errors.Is(err, errBlocks) {
			d.keeping.begin()
		} else {
			d.keeping = patience{}
		}
		return fmt.Errorf("%w, and the damaged file cannot be kept: %w", cause, err)
	}
	defer aside.Close()
	d.board.update(func(s *shown) {
		if s.waits != "" {
			s.damaged, s.waits = "", "" // The file has its place now.
		}
	})
	nudge(d.publish)
	if err := d.agent.cfg.step(ctx, "aside"); err != nil {
		return err
	}
	// From here on the finding can be about a file that is gone. So the next try
	// has to read the file, whatever a report said an hour ago.
	d.doubted = time.Time{}
	d.Finding.Emptying = true
	delete(d.Reached, presentFile)
	d.saveUpkeep()
	if err := store.Refill(d.ctx, d.dir(), d.agent.cfg.BootID, from, aside); err != nil {
		return err
	}
	d.keeping, d.failed = patience{}, 0
	return d.agent.cfg.step(ctx, "emptied")
}

// repairing says on the DatabaseCopy, to the programs, and to a pod that waits
// for its mount what the agent does. It can take minutes.
func (d *database) repairing() {
	const message = "The file was damaged. The agent empties it, and reads back the rows that it finds in a copy of the damaged file. This takes at most about 10 minutes"
	d.board.update(func(s *shown) {
		s.open, s.ready, s.safe, s.evictable, s.reason, s.message, s.failure = false, false, false, false, sqlite.Repairing, message, message
	})
	nudge(d.publish)
}

// notWhole tells the other agents that this copy has not everything. mark saves that
// first, and a disk that takes nothing must not keep them believing it.
func (d *database) notWhole() {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	d.facts.Filled, d.facts.Whole = false, false
	d.agent.announce()
	d.agent.tell(d)
}

// waitsError ends a try to repair a file that needs a person. The file can have the
// only copy of an edit, so the agent does not empty it before it has a copy, however
// long that takes: a person or another node can help with a closed copy, and nobody
// can bring back an edit.
type waitsError struct{ reason, text string }

func (e *waitsError) Error() string { return e.text }

// errNoSchema ends when the API server gives the Database.
var errNoSchema = errors.New("no accepted schema is known here to make the copy again")

// errBlocks is about a file of which the disk did not give all.
var errBlocks = errors.New("the disk did not give a part of the file")

// cannotRepair decides what a failed try means. A write of the agent for itself fails
// on a full disk too, so what it was does not matter. A program that holds the lock of
// the file, and a short lack of memory or of open files, end by themselves.
func (d *database) cannotRepair(ctx context.Context, err error) error {
	err = causeOfOpen(err)
	d.noteDiskError(err)
	if ctx.Err() != nil || lacksMemory(err) || lacksDescriptors(err) || errors.Is(err, store.ErrBusy) || errors.Is(err, errBlocks) || errors.Is(err, errNoSchema) || errors.Is(err, store.ErrChangedSince) {
		return err
	}
	readOnly, full := errors.Is(err, unix.EROFS), d.agent.space.isFull(err)
	if d.failed++; d.failed == 1 && !full && !readOnly {
		return err // One error of the disk is no reason to call a person.
	}
	help := "Repair the disk or its file system, and the agent goes on by itself. "
	switch {
	case readOnly:
		help = "The file system of the copies is read-only. " + help
	case full:
		help = "The disk of the copies is full. Make room, and the agent goes on by itself. "
		if lacks := d.lacksRoom(); lacks > 0 {
			help = fmt.Sprintf("The disk of the copies needs %d MiB more. Make room, and the agent goes on by itself. ", (lacks+1<<20-1)>>20)
		}
	}
	others := "The other nodes go on, and a pod can run there. "
	if d.Finding.Emptying {
		return &waitsError{sqlite.FileDamaged, "The file was damaged. The agent has a copy of it, and cannot make the file again, so it waits. " + others + help + "The error: " + err.Error()}
	}
	return &waitsError{sqlite.DamagedFileNotKept, "The file is damaged, and the agent cannot keep a copy of it, so it changes nothing and waits. The file can have edits that no other node has. " +
		others + help +
		"When nobody needs the edits, or after you copied the files, end the pods of this node that use the database, and delete the files of the database in " + d.dir() + ". The copy then fills from the other nodes. The error: " + err.Error()}
}

// lacksRoom is how many bytes the disk needs for a copy of the damaged file. When it
// has them, the next try comes.
func (d *database) lacksRoom() int64 {
	size, err := store.Look(d.dir())
	if err != nil {
		return 0
	}
	return d.agent.space.makeRoom(size.Database+size.Log, d.sooner)
}

// waitForPlace also ends when the disk has room, or when a person deleted or replaced
// the damaged file.
func (d *database) waitForPlace(limit time.Duration) {
	ctx, cancel := context.WithCancel(d.ctx)
	watched, before := make(chan struct{}), inodeOf(d.dir())
	go func() {
		defer close(watched)
		if err := watchdir.Run(ctx, d.dir(), func() {
			if now := inodeOf(d.dir()); now == 0 || now != before {
				nudge(d.sooner)
			}
		}); err != nil && ctx.Err() == nil {
			d.log.Warn("Watching a damaged file. The next try comes after the pause", "after", limit, "error", err)
		}
	}()
	d.box.idle(limit, d.sooner)
	cancel()
	<-watched
}

var errNoRoom = fmt.Errorf("the disk has too little room for a copy of the damaged file: %w", unix.ENOSPC)

// patience is how long the agent tries to read a damaged file whole. The file can
// have edits that no other node has, so the agent waits for a disk that reads. But
// the programs wait for the copy, so there is an end. A program that holds the lock
// keeps the copy from opening too, so it does not count.
type patience struct{ since time.Time }

func (p *patience) begin() {
	if p.since.IsZero() {
		p.since = time.Now()
	}
}

func (p *patience) over(limit time.Duration) bool {
	return !p.since.IsZero() && time.Since(p.since) >= limit
}

// setAside copies the damaged files. A copy that lacks a block of the disk is an
// error, unless this is the last try. The log can have the newest edits, so a log
// that cannot be read is not the same as none.
func (d *database) setAside(ctx context.Context, last bool) (aside *store.Aside, err error) {
	partial := filepath.Join(d.agent.state.scratch(), "aside-"+d.uid.String())
	defer func() {
		if err != nil {
			if aside != nil {
				aside.Close()
			}
			aside, err = nil, errors.Join(err, removeAll(partial))
		}
	}()
	if err := removeAll(partial); err != nil {
		return nil, err
	}
	if d.lacksRoom() > 0 {
		return nil, errNoRoom
	}
	reached, err := d.reached()
	if err != nil {
		return nil, err
	}
	aside, err = store.SetAside(ctx, d.dir(), partial)
	if err != nil {
		return nil, err
	}
	if lacks := aside.Unreadable; lacks != (store.Unreadable{}) {
		err := fmt.Errorf("%w. Bytes of the database: %d, bytes of its log: %d: %w", errBlocks, lacks.Database, lacks.Log, unix.EIO)
		if !last {
			return aside, err
		}
		d.noteDiskError(err)
	}
	// The names of the files have to be on the disk before the original is empty.
	if err := syncDir(partial); err != nil {
		return aside, err
	}
	to, err := d.agent.state.keep(partial, d.uid, unreadFile, time.Now())
	if err != nil {
		return aside, err
	}
	if err := syncDir(d.agent.state.kept()); err != nil {
		return aside, err
	}
	since, _, _ := strings.Cut(filepath.Base(to), ".")
	d.keepHeld(since)
	d.keepReached(since, reached)
	if err := d.removeCovered(ctx, to); err != nil {
		d.log.Error("Removing an earlier copy of a damaged file", "error", err)
	}
	return aside, nil
}

// empty opens a new copy in the scratch directory, to refill another from. A refill cannot
// change the size of the pages.
func (d *database) empty(ctx context.Context, schema *store.Schema) (*store.Store, func(), error) {
	scratch := filepath.Join(d.agent.state.scratch(), d.uid.String())
	if err := removeAll(scratch); err != nil {
		return nil, nil, err
	}
	st, err := store.Open(ctx, store.Options{Dir: scratch, Schema: schema, BootID: d.agent.cfg.BootID, PageSize: store.PageSizeOf(d.dir())})
	if err != nil {
		return nil, nil, errors.Join(err, removeAll(scratch))
	}
	return st, func() {
		if err := errors.Join(st.Close(), removeAll(scratch)); err != nil {
			d.log.Error("Removing an empty copy", "error", err)
		}
	}, nil
}

// salvaged is what came back from one damaged file.
type salvaged struct {
	store.Salvaged
	back bool // The file lacks edits that the copy had. See lostlog.go.
	err  error
}

func (s salvaged) message() string {
	message := fmt.Sprintf("The file was damaged. Rows that were found in it and are back: %d. Rows that were found and not taken: %d. The copy asks the other nodes for them", s.Rows-s.Unknown, s.untaken())
	if s.err != nil {
		message = "The file was damaged, and the agent could not read it"
		if s.Rows > 0 {
			message += fmt.Sprintf(" whole. Rows that are back: %d", s.Rows-s.Unknown)
		}
		message += ". The copy asks the other nodes for the rows. The damaged file stays on the node, and the agent reads it again after an hour or later, and after a reboot: " + firstLetters(s.err.Error(), 300)
	}
	if s.Unreadable != (store.Unreadable{}) {
		message += fmt.Sprintf(". Bytes that the disk could not read: %d of the database, %d of its log", s.Unreadable.Database, s.Unreadable.Log)
	}
	if s.err != nil {
		return message
	}
	if s.Stopped {
		message += ". The agent stopped to read the file after 10 minutes, the newest edits first"
	}
	if s.back {
		message += ". The file lacks the last edits of the copy, such as a file without its log. Edits that no other node has are lost"
	}
	if s.back || !gaveEverything(s.Salvaged) {
		message += ". The damaged file stays on the node, because it can have edits that did not come back"
	}
	return message
}

// untaken is how many rows have at least a readable key in the damaged file,
// and did not come back from it.
func (s salvaged) untaken() int { return max(0, s.Seen-s.Rows) + s.Unknown }

// salvage reads each damaged file that was set aside and not read yet. A file
// that it cannot read stays, and does not hold up the copy. The copy reads it
// again later. See unreadfiles.go.
//
// Each file has its Event at once, because an error of the next one or of the
// copy would lose the result.
func (d *database) salvage(ctx context.Context, st *store.Store) error {
	files, err := d.agent.state.damagedFiles(d.uid, unreadFile)
	if err != nil {
		d.noteDiskError(err)
		if d.reading.begin(); !d.reading.over(d.agent.cfg.Pace.KeepDamaged) {
			return err
		}
		d.log.Error("Looking for damaged files", "error", err)
	}
	for _, f := range files {
		if _, failed := d.Rereads[f.since]; failed && !d.readable[f.since] {
			continue
		}
		d.repairing()
		if err := d.agent.cfg.step(ctx, "reading"); err != nil {
			return err
		}
		found, err := store.Salvage(ctx, f.dir, st)
		if ctx.Err() != nil {
			return ctx.Err() // The next start reads it again.
		}
		if errors.Is(err, store.ErrBusy) {
			return err
		}
		if d.agent.space.isFull(err) {
			if d.reading.begin(); !d.reading.over(d.agent.cfg.Pace.KeepDamaged) {
				return err
			}
		}
		// A partial read gave rows too.
		if failed := st.Sync(); failed != nil {
			return errors.Join(failed, err)
		}
		if err := d.agent.cfg.step(ctx, "read"); err != nil {
			return err
		}
		back := err == nil && d.wentBack(f, found)
		if err == nil {
			err = d.wasRead(f, found)
		}
		if err != nil {
			d.noteDiskError(err)
			delete(d.readable, f.since)
			d.readLater(f.since)
		}
		all := salvaged{found, back, err}
		d.log.Warn("Read a damaged file", "directory", f.dir, "rows", found.Rows, "seen", found.Seen, "notTaken", all.untaken(), "lostRecords", found.Lost, "problems", found.Problems, "error", err)
		d.warn("CopyDamaged", all.message())
		if back {
			d.warn("WentBack", olderDamagedFile)
		}
	}
	d.reading = patience{}
	return nil
}
