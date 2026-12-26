package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// FileName is the name of the database in the directory of a copy.
const FileName = "database.sqlite"

// files is what a store needs of the file system besides SQLite. The test
// of power cuts has another one, in memory.
type files interface {
	// name is the URI that SQLite opens.
	name() string
	// path is the name of the file.
	path() string
	// prepare makes the directory and an empty database file.
	prepare() error
	// later finds the commits that no connection will show, before the first one. It
	// returns the logs that have them.
	later(ctx context.Context) ([]string, error)
	// ready runs when the log and the shared memory exist.
	ready() error
	inode() (int64, error)
	// stay keeps SQLite from deleting or emptying a file while the store has no
	// connection. Call it when the store has read with one.
	stay() error
	// inPlace returns ErrReplaced when a file is no longer the one that the
	// store has open.
	inPlace() error
	// sync writes the log and the database to disk.
	sync() error
	// again opens the log and the database again, for syncs beside those of sync. The kernel
	// tells an error of the disk once to each open file, so both sides get it.
	again() (sync, close func() error, err error)
	// pending is how many pages of the log are not in the database yet.
	pending() int
	// allMoved is not empty when the database has every page of the log. It is the same text
	// again only when nobody committed and nobody moved a page in between.
	allMoved() string
	// logSize is how many bytes the file of the log has.
	logSize() (int64, error)
	// blocks is how many blocks the database and the log have at most.
	blocks() int64
	close() error
}

type dirFiles struct {
	dir string
	ino uint64 // of the database
	// These stay open for the life of the store. Closing any descriptor of
	// a file drops the POSIX locks that the process has on it. The SQLite
	// of this program uses OFD locks, which do not have that problem, for
	// the database and for the shared memory. A second library in the same
	// process would not.
	database, log, memory *os.File
}

// name needs the inode, so prepare has to run first.
func (d *dirFiles) name() string { return uri(d.dir, d.ino) }
func (d *dirFiles) path() string { return filepath.Join(d.dir, FileName) }

func (d *dirFiles) prepare() error {
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return err
	}
	// Only the owner may write the directory, so no program can delete the
	// log. Every program may write the files. The umask can remove bits, so
	// set both.
	if err := os.Chmod(d.dir, 0o755); err != nil {
		return err
	}
	f, err := openRegular(d.path(), os.O_RDONLY|os.O_CREATE)
	if err != nil {
		return err
	}
	d.database = f
	info, err := f.Stat()
	if err != nil {
		return err
	}
	d.ino = inodeOf(info)
	// SQLite refuses them too, and cannot say why.
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := regular(d.path() + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return f.Chmod(0o666)
}

func (d *dirFiles) ready() (err error) {
	open := func(suffix string) *os.File {
		if err != nil {
			return nil
		}
		var f *os.File
		if f, err = openRegular(d.path()+suffix, os.O_RDONLY); err != nil {
			return nil
		}
		err = f.Chmod(0o666)
		return f
	}
	d.log, d.memory = open("-wal"), open("-shm")
	if err != nil {
		return err
	}
	// The names of new files are in the directory, which has its own sync.
	return syncDirectory(d.dir)
}

// stay takes the two locks of an idle connection, so the files stay as they are
// while the store has none. Without the first, the last program that closes gets
// the exclusive lock on the database, and SQLite then deletes the log. Without
// the second, the next one that opens starts the shared memory again. The places
// are those of os_unix.c in SQLite. A connection of the store has both locks
// already, so no program can have the exclusive one now.
func (d *dirFiles) stay() error {
	for _, l := range []struct {
		f          *os.File
		start, len int64
	}{{d.database, 0x40000002, 510}, {d.memory, 128, 1}} {
		lock := unix.Flock_t{Type: unix.F_RDLCK, Whence: io.SeekStart, Start: l.start, Len: l.len}
		if err := unix.FcntlFlock(l.f.Fd(), unix.F_OFD_SETLK, &lock); err != nil {
			return fmt.Errorf("locking %s: %w", l.f.Name(), err)
		}
	}
	return nil
}

func (d *dirFiles) inPlace() error {
	for _, f := range []*os.File{d.database, d.log, d.memory} {
		if f == nil {
			continue // before ready
		}
		if err := inPlace(f); err != nil {
			return err
		}
	}
	return nil
}

func (d *dirFiles) inode() (int64, error) { return int64(d.ino), nil }

// sync writes the log first. A commit moves from the log to the database
// and never back, so a commit that leaves the log during the first sync is
// in the database before the second one. The database needs its sync
// because a program with synchronous=OFF can move commits there without one.
func (d *dirFiles) sync() error {
	for _, f := range []*os.File{d.log, d.database} {
		if err := inPlace(f); err != nil {
			return err
		}
		if err := datasync(f); err != nil {
			return fmt.Errorf("syncing %s: %w", f.Name(), err)
		}
	}
	return nil
}

func (d *dirFiles) again() (sync, close func() error, err error) {
	own := &dirFiles{}
	for _, f := range []struct {
		from *os.File
		to   **os.File
	}{{d.log, &own.log}, {d.database, &own.database}} {
		// This is the same file also when somebody replaced the one with that name.
		fd, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", f.from.Fd()), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, nil, errors.Join(fmt.Errorf("opening %s again: %w", f.from.Name(), err), own.close())
		}
		*f.to = os.NewFile(uintptr(fd), f.from.Name())
	}
	return own.sync, own.close, nil
}

func datasync(f *os.File) error {
	if _, failed := firstFault("sync", f.Name(), 0, 1); failed {
		return unix.EIO
	}
	for {
		if err := unix.Fdatasync(int(f.Fd())); err != unix.EINTR {
			return err
		}
	}
}

// ErrReplaced means that a program deleted or replaced a file of the copy.
// Programs that opened the old file and the new one do not see each other.
var ErrReplaced = errors.New("the file was deleted or replaced while the copy was open")

func inPlace(f *os.File) error {
	open, err := f.Stat()
	if err != nil {
		return err
	}
	named, err := os.Lstat(f.Name())
	if errors.Is(err, os.ErrNotExist) || err == nil && !os.SameFile(open, named) {
		return fmt.Errorf("%s: %w", f.Name(), ErrReplaced)
	}
	return err
}

// The places in the shared memory, from https://sqlite.org/walformat.html:
// the header twice, then the number of pages already in the database.
const (
	memoryHeader  = 48
	memoryLastAt  = 16 // mxFrame
	memoryDoneAt  = 2 * memoryHeader
	memoryNeeded  = memoryDoneAt + 4
	pendingUnsure = math.MaxInt32
)

// pending reads the numbers without a lock. A torn read gives a wrong
// number once, and costs one checkpoint more or less.
func (d *dirFiles) pending() int {
	b := make([]byte, memoryNeeded)
	if _, err := d.memory.ReadAt(b, 0); err != nil {
		return pendingUnsure
	}
	if string(b[:memoryHeader]) != string(b[memoryHeader:2*memoryHeader]) {
		return pendingUnsure
	}
	last := binary.NativeEndian.Uint32(b[memoryLastAt:])
	done := binary.NativeEndian.Uint32(b[memoryDoneAt:])
	return max(0, int(last)-int(done))
}

func (d *dirFiles) allMoved() string { return allMoved(d.memory) }

// allMoved has the header, which each commit changes, and how many pages were moved.
func allMoved(memory io.ReaderAt) string {
	b := make([]byte, memoryNeeded)
	if _, err := memory.ReadAt(b, 0); err != nil || string(b[:memoryHeader]) != string(b[memoryHeader:2*memoryHeader]) {
		return ""
	}
	if string(b[memoryLastAt:memoryLastAt+4]) != string(b[memoryDoneAt:memoryNeeded]) {
		return ""
	}
	return string(b)
}

func (d *dirFiles) logSize() (int64, error) {
	info, err := d.log.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (d *dirFiles) blocks() (all int64) { return blocksIn(d.dir) }

func blocksIn(dir string) (all int64) {
	for _, name := range []string{FileName, FileName + "-wal"} {
		if info, err := regular(filepath.Join(dir, name)); err == nil {
			all += info.Size()/blockSize + 1
		}
	}
	return all
}

func (d *dirFiles) close() (err error) {
	for _, f := range []*os.File{d.database, d.log, d.memory} {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}
	return err
}
