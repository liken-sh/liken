package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A damaged file can have the only copy of an edit, so the name of its directory
// in kept/ says what the agent knows about it, and nothing depends on memory.
const (
	// unreadFile was not read to its end yet. The agent reads it again.
	unreadFile = "unread"
	// incompleteFile was read, and something in it did not come back.
	incompleteFile = "incomplete"
	// salvagedFile gave everything that it had.
	salvagedFile = "damaged"
)

// damagedFileNotRead is the reason of SafeToRemove while a damaged file can have
// an edit that did not come back.
const damagedFileNotRead = "DamagedFileNotRead"

// keptFile is a directory in kept/ with a damaged file of a copy.
type keptFile struct{ dir, since, why string }

// damagedFiles are the damaged files of a copy with one of the names, the oldest
// first.
func (s state) damagedFiles(u uid, names ...string) (files []keptFile, err error) {
	entries, err := readDir(s.kept())
	for _, entry := range entries {
		since, why, _ := strings.Cut(entry.Name(), "."+u.String()+".")
		if slices.Contains(names, why) {
			files = append(files, keptFile{filepath.Join(s.kept(), entry.Name()), since, why})
		}
	}
	return files, err
}

// needed are the files that keep the condition SafeToRemove False. Only a person
// removes them, or a later read that gives everything.
func (s state) needed(u uid) (dirs []string, err error) {
	files, err := s.damagedFiles(u, unreadFile, incompleteFile)
	logs, failed := s.laterLogs(u)
	files, err = append(files, logs...), errors.Join(err, failed)
	for _, f := range files {
		dirs = append(dirs, f.dir)
	}
	return dirs, err
}

// throwAway removes a directory from kept/. It goes to scratch/ first, so a power
// cut leaves no half of a damaged file that nobody could read.
func (s state) throwAway(f keptFile) error {
	to := filepath.Join(s.scratch(), filepath.Base(f.dir))
	if err := rename(f.dir, to); err != nil {
		return err
	}
	return errors.Join(syncDir(s.kept()), removeAll(to))
}

// removeCovered bounds how many unread files the tries of one repair leave. It
// compares the bytes, and removes a file that a newer one has whole.
//
// The oldest file goes only when the newer one is the same. A refill that a power
// cut ended can leave its own blocks at the end of the log, and then the salvage of
// the newer file gives less.
func (d *database) removeCovered(ctx context.Context, newer string) error {
	files, err := d.agent.state.damagedFiles(d.uid, unreadFile)
	for i, f := range files {
		if f.dir == newer {
			continue
		}
		covered, e := covers(ctx, newer, f.dir)
		if covered && i == 0 {
			covered, e = covers(ctx, f.dir, newer)
		}
		if covered {
			d.log.Info("Removing a copy of a damaged file that a newer one has whole", "directory", f.dir)
			d.passReached(f, newer)
			e = d.agent.state.throwAway(f)
		}
		err = errors.Join(err, e)
	}
	return err
}

// covers reports whether one directory has everything of another: the same
// database, and a log that begins with the other's.
func covers(ctx context.Context, newer, older string) (bool, error) {
	entries, err := readDir(older)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		a, err := os.Open(filepath.Join(older, entry.Name()))
		if err != nil {
			return false, err
		}
		defer a.Close()
		b, err := os.Open(filepath.Join(newer, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		defer b.Close()
		if same, err := beginsWith(ctx, b, a, entry.Name() == store.FileName); !same || err != nil {
			return false, err
		}
	}
	return len(entries) > 0, nil
}

func beginsWith(ctx context.Context, long, short io.Reader, whole bool) (bool, error) {
	a, b := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, err := io.ReadFull(short, a)
		ended := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !ended {
			return false, err
		}
		part := b[:n]
		if ended && whole {
			part = b // One more byte would show that the file is longer.
		}
		m, err := io.ReadFull(long, part)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return false, err
		}
		if m < n || ended && whole && m != n || string(a[:n]) != string(b[:n]) {
			return false, nil
		}
		if ended {
			return true, nil
		}
	}
}

// nextRead is when the agent reads a damaged file again after a read that failed.
type nextRead struct {
	Failed time.Time     `json:"failed"`
	Pause  time.Duration `json:"pause"`
	Boot   string        `json:"boot"`
}

// readLater puts the next read off for an hour, and for twice as long each time,
// up to a day. More reads can make a bad disk worse.
func (d *database) readLater(since string) {
	first := d.agent.cfg.Pace.Reread
	pause := min(max(2*d.Rereads[since].Pause, first), 24*first)
	d.Rereads[since] = nextRead{time.Now().UTC(), pause, d.agent.cfg.BootID}
	d.saveUpkeep()
}

// due is now after a boot, because somebody can have changed the disk or a cable.
// A clock that went back must not put the read off for longer.
func (r nextRead) due(now time.Time, boot string) time.Time {
	if r.Boot != boot || r.Failed.After(now) {
		return now
	}
	return r.Failed.Add(r.Pause)
}

// reread is a read of the unread files in the background. The copy is in use
// meanwhile. It opens again for the salvage only when the disk gave every byte, so
// a bad disk does not close it each time.
type reread struct {
	at   time.Time // of the next one, and zero when there is none
	stop context.CancelFunc
	done chan rereadResult // nil when none runs
}

type rereadResult struct {
	file keptFile
	err  error
}

// errReadable ends the loop of a copy whose damaged file can be read now.
var errReadable = errors.New("a damaged file can be read now")

// nextReread looks which file is the next. A file without an entry was never read,
// and the open of the copy did that already or failed.
func (l *live) nextReread(now time.Time) (next keptFile) {
	l.reread.at = time.Time{}
	files, err := l.d.agent.state.damagedFiles(l.d.uid, unreadFile)
	logs, failed := l.d.agent.state.laterLogs(l.d.uid)
	files = append(files, logs...)
	if err = errors.Join(err, failed); err != nil {
		l.d.log.Error("Looking for damaged files", "error", err)
		l.reread.at = now.Add(l.d.agent.cfg.Pace.Reread)
		return next
	}
	for _, f := range files {
		if at := l.d.Rereads[f.since].due(now, l.d.agent.cfg.BootID); l.reread.at.IsZero() || at.Before(l.reread.at) {
			l.reread.at, next = at, f
		}
	}
	return next
}

func (l *live) startReread(now time.Time) {
	f := l.nextReread(now)
	if f.dir == "" || now.Before(l.reread.at) {
		return
	}
	l.reread.at = time.Time{}
	ctx, stop := context.WithCancel(l.d.ctx)
	done := make(chan rereadResult, 1)
	l.reread.stop, l.reread.done = stop, done
	go func() { done <- rereadResult{f, readWhole(ctx, f.dir)} }()
}

func (l *live) wasReread(r rereadResult) error {
	l.endReread()
	switch {
	case r.err == nil:
		l.d.readable[r.file.since] = true
		return errReadable
	case errors.Is(r.err, context.Canceled):
		return nil
	case errors.Is(r.err, fs.ErrNotExist): // A person removed it.
		delete(l.d.Rereads, r.file.since)
	default:
		l.d.log.Warn("A damaged file still cannot be read", "directory", r.file.dir, "error", r.err)
		l.d.noteDiskError(r.err)
		l.d.readLater(r.file.since)
	}
	l.nextReread(time.Now())
	return nil
}

func (l *live) endReread() {
	if l.reread.done != nil {
		l.reread.stop()
		l.reread.done = nil
	}
}

// readWhole reads every byte of the files in a directory, or of one log.
func readWhole(ctx context.Context, dir string) error {
	if strings.HasPrefix(filepath.Base(dir), laterLog) {
		return readBytes(ctx, dir)
	}
	entries, err := readDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := readBytes(ctx, filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func readBytes(ctx context.Context, name string) error {
	if err := planned("read", name); err != nil {
		return err
	}
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	// The pages that the kernel has in memory say nothing about the disk.
	if err := unix.Fadvise(int(file.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		return err
	}
	buffer := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := file.Read(buffer); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// wasRead gives a damaged file the name that says what came back. Only a file that
// gave everything can go when the disk is short. When the time ended first,
// another read would give the same rows and close the copy as long again, so the
// agent does not try.
func (d *database) wasRead(f keptFile, found store.Salvaged) error {
	delete(d.Rereads, f.since)
	delete(d.readable, f.since)
	needed := d.wentBack(f, found) || d.uncounted(f, found) || !gaveEverything(found) && !d.isHeld(f.since, f.dir, found)
	delete(d.Held, f.since)
	delete(d.Reached, f.since)
	why := salvagedFile
	if needed {
		why = incompleteFile
	} else if d.agent.space.short() {
		return d.agent.state.throwAway(f)
	}
	seconds, err := strconv.ParseInt(f.since, 10, 64)
	if err != nil {
		return err
	}
	_, err = d.agent.state.keep(f.dir, d.uid, why, time.Unix(seconds, 0))
	nudge(d.agent.retired)
	return errors.Join(err, syncDir(d.agent.state.kept()))
}

func gaveEverything(found store.Salvaged) bool {
	return !found.Stopped && !found.GuessedSchema && len(found.Problems) == 0 && found.LeftOut == 0 && found.Rows >= found.Seen && found.Unknown == 0
}
