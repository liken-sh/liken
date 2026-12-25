package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Aside is a damaged file that SetAside copied. Until Close, it keeps the lock of a
// checkpoint. So no commit gets from the log into the database, and the copy of the
// database stays right. Programs can commit, and only the log grows. Before the
// contents of the file go, Refill adds what is new in the log to the copy.
type Aside struct {
	// Unreadable is what the disk did not give.
	Unreadable Unreadable

	files  *dirFiles
	memory *os.File // the shared memory, with the locks
	size   int64    // of the database
	time   time.Time
	// kept is the copy of the log. The directory can get another name meanwhile.
	kept *os.File
	// from is where the log ended, and to where its copy ends.
	from, to logEnd
	// examined is whether Examine read the files, and there is no copy.
	examined bool
	// broken is whether something of the present log is after a damaged place. The
	// copy must go on to say that.
	broken bool
}

// ErrChangedSince means that somebody replaced or changed the files between SetAside
// and Refill in spite of the locks, or that a program committed after Examine began.
// Refill changed nothing. Call SetAside or Examine again.
var ErrChangedSince = errors.New("the damaged file changed since it was copied")

// The bytes of the shared memory that SQLite locks, as the document "WAL-mode File
// Format" says. A connection that has no lock on the database itself deletes
// the log when it closes as the last one, and the lock of stay prevents that.
const (
	writeLock      = 120
	checkpointLock = 121
)

// hold takes the locks. First, SQLite opens the files, which makes the shared memory,
// and finds the end of the log when no program has it open. With the lock of the
// checkpoint, no other connection could do that. SQLite does so before it looks at
// the contents of the database, so a damaged one is no problem here.
func hold(ctx context.Context, dir string) (a *Aside, err error) {
	a = &Aside{files: &dirFiles{dir: dir}}
	defer func() {
		if err != nil {
			err = errors.Join(err, a.Close())
			a = nil
		}
	}()
	if err := a.files.prepare(); err != nil {
		return a, err
	}
	// Without the file, SQLite would ask the first page whether there is a log.
	log, err := openRegular(a.files.path()+"-wal", os.O_RDONLY|os.O_CREATE)
	if err != nil {
		return a, err
	}
	if err := log.Close(); err != nil {
		return a, err
	}
	c, err := connectToBroken(ctx, a.files)
	if err != nil {
		return a, err
	}
	defer func() { err = errors.Join(err, c.close()) }()
	opened := c.guard(func() error {
		return c.withReset(func() error { return c.c.Exec(`SELECT count(*) FROM sqlite_schema`) })
	})
	if err := a.files.ready(); err != nil {
		return a, errors.Join(err, opened)
	}
	if err := a.files.stay(); err != nil {
		return a, err
	}
	if a.memory, err = openRegular(a.files.path()+"-shm", os.O_RDWR); err != nil {
		return a, errors.Join(err, opened)
	}
	if err := a.lock(ctx, checkpointLock); err != nil {
		return a, err
	}
	if a.from, err = a.logEnd(); err != nil {
		return a, errors.Join(err, opened)
	}
	info, err := a.files.database.Stat()
	if err != nil {
		return a, err
	}
	a.size, a.time = info.Size(), info.ModTime()
	return a, nil
}

// lock waits at most as long as the store waits for a program.
func (a *Aside) lock(ctx context.Context, at int64) error {
	return (&lockWaits{}).lock(ctx, a.memory.Fd(), at, defaultBusyLimit)
}

// unlock gives back both locks.
func (a *Aside) unlock() error {
	lock := unix.Flock_t{Type: unix.F_UNLCK, Whence: io.SeekStart, Start: writeLock, Len: 2}
	return unix.FcntlFlock(a.memory.Fd(), unix.F_OFD_SETLK, &lock)
}

// Close gives back the locks. A second call does nothing.
func (a *Aside) Close() (err error) {
	if a == nil || a.files == nil {
		return nil
	}
	for _, f := range []*os.File{a.memory, a.kept} {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}
	err = errors.Join(err, a.files.close())
	a.files, a.memory, a.kept = nil, nil, nil
	return err
}

// logEnd is the last commit in a log: the number of its last frame, the salts of the
// log, and the checksum over all frames up to there.
type logEnd struct {
	salts  [8]byte
	frames int64
	sum    logSum
}

// logEnd reads it from the shared memory, which is right also when the log has a
// damaged frame. Nobody may write meanwhile, or the read can be torn.
func (a *Aside) logEnd() (end logEnd, err error) {
	b := make([]byte, 2*memoryHeader)
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		if _, err := a.memory.ReadAt(b, 0); err != nil && !errors.Is(err, io.EOF) {
			return end, err
		}
		if b[12] == 1 && bytes.Equal(b[:memoryHeader], b[memoryHeader:]) {
			break
		}
		if time.Since(start) >= time.Second {
			return end, errors.New("the shared memory of the log has no valid header")
		}
	}
	end.frames = int64(binary.NativeEndian.Uint32(b[memoryLastAt:]))
	end.sum = logSum{binary.NativeEndian.Uint32(b[24:]), binary.NativeEndian.Uint32(b[28:])}
	copy(end.salts[:], b[32:])
	return end, nil
}

// copyLog needs the write lock for a moment. The log is short, unless a program
// kept a transaction open for long.
func (a *Aside) copyLog(ctx context.Context, to string) error {
	if err := a.lock(ctx, writeLock); err != nil {
		return err
	}
	if err := a.inPlace(); err != nil {
		return err
	}
	var err error
	if a.Unreadable.Log, err = copyFile(ctx, a.files.path()+"-wal", to); err != nil && !errors.Is(err, errNoBlock) {
		return err
	}
	if a.from, err = a.logEnd(); err != nil {
		return err
	}
	a.to = a.from
	unlock := unix.Flock_t{Type: unix.F_UNLCK, Whence: io.SeekStart, Start: writeLock, Len: 1}
	if err := unix.FcntlFlock(a.memory.Fd(), unix.F_OFD_SETLK, &unlock); err != nil {
		return err
	}
	// An error of this disk counts as a damaged log.
	log, err := readLog(filepath.Dir(to), &unread{})
	if err != nil {
		return err
	}
	a.broken = log.unread
	a.kept, err = openRegular(to, os.O_RDWR)
	return err
}

// inPlace is whether the locks did what they are for.
func (a *Aside) inPlace() error {
	if err := errors.Join(a.files.inPlace(), inPlace(a.memory)); err != nil {
		return fmt.Errorf("%w: %w", ErrChangedSince, err)
	}
	info, err := a.files.database.Stat()
	if err != nil {
		return err
	}
	if info.Size() != a.size || !info.ModTime().Equal(a.time) {
		return ErrChangedSince
	}
	return nil
}
