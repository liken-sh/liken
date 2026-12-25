package store

import (
	"io"
	"os"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/sys/unix"
)

// temporaryFile is what SQLite puts aside during a statement: the old pages, for the case
// that the statement fails, or rows to sort. The agent's container can write nowhere but
// to the copies, so there is no directory for such files.
//
// Nearly all of them are small and stay in memory. An index over a million rows needs more
// than an agent should take, so a larger one goes to the disk of the copy. It has no name
// there: programs do not see it, and the kernel removes it when the agent ends. A disk that
// is full, or cannot have such a file, leaves it in memory.
type temporaryFile struct {
	dir    string
	memory []byte
	file   *os.File
	stays  bool // whether the disk did not take it
}

const (
	mostTemporary = 1 << 20
	// mostWithoutDisk is what one connection of the driver can have.
	mostWithoutDisk = 256 << 20
)

func (f *temporaryFile) WriteAt(p []byte, at int64) (int, error) {
	end := at + int64(len(p))
	if f.file == nil && !f.stays && end > mostTemporary {
		f.stays = !f.move()
	}
	if f.file != nil {
		return f.file.WriteAt(p, at)
	}
	if end > mostWithoutDisk {
		return 0, sqlite3.FULL
	}
	if more := end - int64(len(f.memory)); more > 0 {
		f.memory = append(f.memory, make([]byte, more)...)
	}
	return copy(f.memory[at:], p), nil
}

func (f *temporaryFile) move() bool {
	fd, err := unix.Open(f.dir, unix.O_TMPFILE|unix.O_RDWR|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return false
	}
	file := os.NewFile(uintptr(fd), f.dir)
	if _, err := file.WriteAt(f.memory, 0); err != nil {
		_ = file.Close()
		return false
	}
	f.file, f.memory = file, nil
	return true
}

func (f *temporaryFile) ReadAt(p []byte, at int64) (int, error) {
	if f.file != nil {
		return f.file.ReadAt(p, at)
	}
	n := copy(p, f.memory[min(at, int64(len(f.memory))):])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *temporaryFile) Truncate(size int64) error {
	if f.file != nil {
		return f.file.Truncate(size)
	}
	f.memory = f.memory[:min(size, int64(len(f.memory)))]
	return nil
}

func (f *temporaryFile) Size() (int64, error) {
	if f.file == nil {
		return int64(len(f.memory)), nil
	}
	info, err := f.file.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (f *temporaryFile) Close() error {
	if f.memory = nil; f.file != nil {
		return f.file.Close()
	}
	return nil
}

// Nobody else has the file, and after a power cut nobody needs it.
func (f *temporaryFile) Sync(vfs.SyncFlag) error                         { return nil }
func (f *temporaryFile) Lock(vfs.LockLevel) error                        { return nil }
func (f *temporaryFile) Unlock(vfs.LockLevel) error                      { return nil }
func (f *temporaryFile) CheckReservedLock() (bool, error)                { return false, nil }
func (f *temporaryFile) SectorSize() int                                 { return 0 }
func (f *temporaryFile) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }
