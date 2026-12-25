package store

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
)

// ErrPartlyRead means that the disk or the memory failed while Salvage read the
// damaged file. That proves nothing about the contents of the file. The rows that
// Salvage could read are in the copy. Keep the file and call Salvage again later:
// it finds the rest, and the rows that are back already do not change.
//
// The error is also an sqlite3.IOERR or an ErrMemory.
var ErrPartlyRead = errors.New("a part of the damaged file was not read")

// unread is the first failure of the disk or the memory during a salvage. The
// reader of the file notes it, so no caller can lose it.
type unread struct {
	why error
	// log is whether a part of the log is missing for SQLite.
	log bool
}

func (u *unread) disk(err error) { u.note(fmt.Errorf("%w: %w", sqlite3.IOERR, err)) }

func (u *unread) note(err error) {
	if u.why == nil {
		u.why = err
	}
}

func (u *unread) error() error {
	if u.why == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrPartlyRead, u.why)
}

// keptFile is a damaged file or its copy.
type keptFile struct{ *os.File }

func (f keptFile) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.File.ReadAt(p, at)
	if aheadFails(f.Name(), at, int64(len(p))) {
		n, err = 0, unix.EIO
	}
	if isBadBlock(err) {
		n, err = readAround(f.File, f.Fd(), p, at)
	}
	if block, failed := firstFault("read", f.Name(), at, int64(n)); failed {
		// The kernel gives what is before a bad block.
		return int(max(0, block-at)), &os.PathError{Op: "read", Path: f.Name(), Err: unix.EIO}
	}
	return n, err
}

func (f keptFile) WriteAt(p []byte, at int64) (int, error) {
	if _, failed := firstFault("write", f.Name(), at, int64(len(p))); failed {
		return 0, &os.PathError{Op: "write", Path: f.Name(), Err: unix.EIO}
	}
	return f.File.WriteAt(p, at)
}

func (f keptFile) Sync() error {
	if _, failed := firstFault("sync", f.Name(), 0, 1); failed {
		return &os.PathError{Op: "sync", Path: f.Name(), Err: unix.EIO}
	}
	return f.File.Sync()
}

// diskFailed is whether a read ended for another reason than the end of the file.
func diskFailed(err error) bool { return err != nil && !errors.Is(err, io.EOF) }
