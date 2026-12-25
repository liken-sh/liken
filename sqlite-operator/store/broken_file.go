package store

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// brokenConn is a connection to a file whose contents are given up.
type brokenConn struct {
	*conn
	vfs string
	*mending
}

// mending is how the files of such a connection differ from others.
type mending struct {
	// mends is whether SQLite gets zeros for a page that the disk does not give. The
	// refill writes a new page over each old one, but SQLite reads the old one first.
	mends bool
	// beforeWrite runs once before the first write to the log. SQLite has the write
	// lock then, and nothing of the transaction is in the file yet. SQLite does not
	// pass on its error, so it is also in stopped.
	beforeWrite func() error
	stopped     error
}

// connectToBroken sets only what works without a read of the file. Most
// pragmas read the schema first.
func connectToBroken(ctx context.Context, f *dirFiles) (*brokenConn, error) {
	b := &brokenConn{vfs: fmt.Sprint("liken-broken-", damagedCount.Add(1)), mending: &mending{mends: true}}
	vfs.Register(b.vfs, brokenFiles{filesIn(f.dir), b.mending})
	c, err := sqlite3.OpenFlags(uriWith(b.vfs, f.dir, f.ino), sqlite3.OPEN_READWRITE|sqlite3.OPEN_URI)
	if err != nil {
		vfs.Unregister(b.vfs)
		return nil, err
	}
	b.conn = &conn{c: c}
	c.SetInterrupt(ctx)
	if err := errors.Join(keepFiles(c), c.BusyTimeout(busyTimeout)); err != nil {
		return nil, errors.Join(err, b.close())
	}
	return b, nil
}

func (b *brokenConn) close() error {
	defer vfs.Unregister(b.vfs)
	return b.conn.close()
}

type brokenFiles struct {
	ownFiles
	*mending
}

func (v brokenFiles) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	f, got, err := v.ownFiles.OpenFilename(name, flags)
	if disk, ok := f.(realFile); ok && err == nil {
		return &brokenFile{disk, v.mending, flags&vfs.OPEN_WAL != 0}, got, nil
	}
	return f, got, err
}

type brokenFile struct {
	realFile
	*mending
	isLog bool
}

func (f *brokenFile) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.realFile.ReadAt(p, at)
	if f.mends && diskFailed(err) {
		clear(p)
		return len(p), nil
	}
	return n, err
}

func (f *brokenFile) WriteAt(p []byte, at int64) (int, error) {
	if before := f.beforeWrite; f.isLog && before != nil {
		f.beforeWrite = nil
		if f.stopped = before(); f.stopped != nil {
			return 0, sqlite3.IOERR_WRITE
		}
	}
	n, err := f.realFile.WriteAt(p, at)
	if f.isLog && isBadBlock(err) {
		size, sizeErr := f.Size()
		if sizeErr != nil {
			return n, err
		}
		return overwrite(f.realFile, size, p, at)
	}
	return n, err
}

// overwrite writes whole blocks. A frame of the log begins and ends within one, and
// the kernel then has to read the rest of the block first. When the disk does not
// give it, only a write of the whole block helps, for which the disk takes another
// sector. What the block had besides is gone already.
func overwrite(f interface {
	io.ReaderAt
	io.WriterAt
	Truncate(int64) error
}, size int64, p []byte, at int64) (int, error) {
	from, to := at-at%blockSize, at+int64(len(p))
	end := max(to, min(size, (to+blockSize-1)/blockSize*blockSize))
	whole := make([]byte, (end-from+blockSize-1)/blockSize*blockSize)
	for _, edge := range []int64{from, to - to%blockSize} {
		if edge >= end {
			continue
		}
		block := whole[edge-from : min(edge-from+blockSize, end-from)]
		if _, err := f.ReadAt(block, edge); diskFailed(err) {
			copy(block, unreadableBlock)
		}
	}
	copy(whole[at-from:], p)
	if _, err := f.WriteAt(whole, from); err != nil {
		return 0, err
	}
	if end%blockSize != 0 { // The rest of the last block is after the end of the file.
		return len(p), f.Truncate(end)
	}
	return len(p), nil
}
