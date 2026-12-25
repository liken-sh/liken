package store

import (
	"io"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/util/vfsutil"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/sys/unix"
)

// readahead is the largest block that the kernel reads at once.
const readahead = 512 * blockSize

// readAround reads again after an error of the disk. One bad sector fails the
// whole block that the kernel reads, up to 512 pages, and each page of that block
// gives the error until the kernel forgets it. So this drops the block from the
// memory of the kernel, and asks for one page at a time. Like the kernel, it gives
// what is before the first page that is really bad.
//
// Other processes profit too: the good pages are then in the memory of the kernel.
func readAround(disk io.ReaderAt, fd uintptr, p []byte, at int64) (n int, err error) {
	from := at - at%readahead
	size := (at + int64(len(p)) - from + readahead - 1) / readahead * readahead
	// The advice can fail, and then the reads tell.
	_ = unix.Fadvise(int(fd), 0, 0, unix.FADV_RANDOM)
	defer func() { _ = unix.Fadvise(int(fd), 0, 0, unix.FADV_NORMAL) }()
	_ = unix.Fadvise(int(fd), from, size, unix.FADV_DONTNEED)
	for n < len(p) && err == nil {
		place := at + int64(n)
		end := n + int(min(blockSize-place%blockSize, int64(len(p)-n)))
		var m int
		m, err = disk.ReadAt(p[n:end], place)
		n += m
	}
	return n, err
}

// realFile is a file of SQLite on a real disk. It passes on what SQLite uses of
// the file of the driver.
type realFile struct {
	vfs.File
	fd     uintptr
	path   string
	faults bool // whether FailIO and FailReadahead are for it
}

func (f realFile) ReadAt(p []byte, at int64) (n int, err error) {
	if n, err = f.File.ReadAt(p, at); f.faults && aheadFails(f.path, at, int64(len(p))) {
		n, err = 0, unix.EIO
	}
	if isBadBlock(err) {
		n, err = readAround(f.File, f.fd, p, at)
	}
	if f.fails("read", at, int64(len(p))) {
		return 0, sqlite3.IOERR_READ
	}
	return n, err
}

func (f realFile) fails(op string, at, size int64) bool {
	if !f.faults {
		return false
	}
	_, failed := firstFault(op, f.path, at, size)
	return failed
}

func (f realFile) WriteAt(p []byte, at int64) (int, error) {
	if f.fails("write", at, int64(len(p))) {
		return 0, unix.EIO
	}
	return f.File.WriteAt(p, at)
}

func (f realFile) Truncate(size int64) error {
	if f.fails("write", size, 1) {
		return sqlite3.IOERR_TRUNCATE
	}
	return f.File.Truncate(size)
}

func (f realFile) Sync(flags vfs.SyncFlag) error {
	if f.fails("sync", 0, 1) {
		return sqlite3.IOERR_FSYNC
	}
	return f.File.Sync(flags)
}

func (f realFile) LockState() vfs.LockLevel       { return vfsutil.WrapLockState(f.File) }
func (f realFile) PersistWAL() bool               { return vfsutil.WrapPersistWAL(f.File) }
func (f realFile) SetPersistWAL(keep bool)        { vfsutil.WrapSetPersistWAL(f.File, keep) }
func (f realFile) SizeHint(size int64) error      { return vfsutil.WrapSizeHint(f.File, size) }
func (f realFile) HasMoved() (bool, error)        { return vfsutil.WrapHasMoved(f.File) }
func (f realFile) SharedMemory() vfs.SharedMemory { return vfsutil.WrapSharedMemory(f.File) }
