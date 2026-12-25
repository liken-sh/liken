package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/sys/unix"
)

// lockToWrite takes the write lock before the transaction that needs it. BEGIN IMMEDIATE
// opens a snapshot first, and then asks for the lock. When a program commits between the
// two, SQLite starts again, although the lock is free. Beside a program that commits all
// the time, one write of the agent then waits for seconds.
//
// The lock belongs to the open file of this connection. So SQLite gets it again in the
// transaction, and gives it back at the end. Without a transaction, unlock gives it back.
func (c *conn) lockToWrite(ctx context.Context, limit time.Duration) error {
	memory, err := c.openMemory()
	if err != nil || memory == noFile {
		return err
	}
	return c.waits.lock(ctx, memory, writeLock, limit)
}

func (c *conn) openMemory() (uintptr, error) {
	memory, err := c.sharedMemory()
	if err == nil && memory == noFile {
		// The first read opens the shared memory. The transaction has the same error
		// when the file is damaged.
		script(c.c, `SELECT count(*) FROM sqlite_schema`)
		return c.sharedMemory()
	}
	return memory, err
}

// nobodyWrites is whether the write lock is free.
func (c *conn) nobodyWrites() (bool, error) { return c.isFree(writeLock) }

// isFree is whether nobody else has a lock of the shared memory.
func (c *conn) isFree(place int64) (bool, error) {
	memory, err := c.openMemory()
	if err != nil || memory == noFile {
		return true, err
	}
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: place, Len: 1}
	err = unix.FcntlFlock(memory, unix.F_OFD_GETLK, &lock)
	return lock.Type == unix.F_UNLCK, err
}

func (c *conn) unlock() error {
	memory, err := c.sharedMemory()
	if err != nil || memory == noFile {
		return err
	}
	lock := unix.Flock_t{Type: unix.F_UNLCK, Whence: io.SeekStart, Start: writeLock, Len: 1}
	return unix.FcntlFlock(memory, unix.F_OFD_SETLK, &lock)
}

// noFile is what the method Fd of a file that is not open returns.
const noFile = ^uintptr(0)

// sharedMemory is the file that has the locks of this connection. A database in memory, or
// one without a log, has none.
func (c *conn) sharedMemory() (uintptr, error) {
	pointer, err := c.c.FileControl("main", sqlite3.FCNTL_FILE_POINTER)
	if file, ok := pointer.(vfs.FileSharedMemory); ok {
		if memory, ok := file.SharedMemory().(interface{ Fd() uintptr }); ok {
			return memory.Fd(), nil
		}
	}
	return noFile, err
}

// lockWaits takes locks of the shared memory. Only one goroutine can use it at a time.
type lockWaits struct {
	// open is a wait of the kernel that has not ended.
	open *kernelWait
}

type kernelWait struct {
	file *os.File
	got  chan error
}

// lock returns ErrBusy at the limit. Between two large commits, a program gives the lock
// back for some microseconds, and somebody who sleeps and asks again can miss that for
// seconds. The kernel wakes a waiter at that moment.
func (w *lockWaits) lock(ctx context.Context, file uintptr, at int64, limit time.Duration) error {
	lock := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: at, Len: 1}
	end := time.Now().Add(limit)
	for {
		err := unix.FcntlFlock(file, unix.F_OFD_SETLK, &lock)
		if err == nil || !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EACCES) {
			return err
		}
		left := time.Until(end)
		if left <= 0 || ctx.Err() != nil {
			return errors.Join(ErrBusy, ctx.Err())
		}
		if err := w.untilFree(ctx, file, lock, left); err != nil {
			return err
		}
	}
}

// untilFree returns when the lock is free, or at the limit. The wait of the kernel has no
// limit, so another thread does it, and it can go on after that. The next call then uses
// the same one. Otherwise each try beside a long transaction would leave a thread.
//
// The wait has an open file of its own, because a lock that it got late would otherwise be
// one of the connection. The caller has to ask for the lock itself. A program that asks
// in between can be first, and then the caller waits again.
func (w *lockWaits) untilFree(ctx context.Context, file uintptr, lock unix.Flock_t, limit time.Duration) error {
	if w.open == nil {
		own, err := os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", file), os.O_RDWR, 0)
		if err != nil {
			return err
		}
		w.open = &kernelWait{file: own, got: make(chan error)}
		go w.open.wait(lock)
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err, has := <-w.open.got:
		if has { // The end of its file gives the lock back.
			err = errors.Join(err, w.open.file.Close())
		}
		w.open = nil
		return err
	case <-timer.C:
	case <-ctx.Done():
	}
	return nil
}

func (k *kernelWait) wait(lock unix.Flock_t) {
	err := unix.FcntlFlock(k.file.Fd(), unix.F_OFD_SETLKW, &lock)
	for errors.Is(err, unix.EINTR) {
		err = unix.FcntlFlock(k.file.Fd(), unix.F_OFD_SETLKW, &lock)
	}
	select {
	case k.got <- err:
	default:
		// Nobody waits now, so the programs get the lock back at once.
		k.file.Close()
		close(k.got)
	}
}
