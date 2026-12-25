package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// SetAside copies the damaged database in dir, and its log, to another
// directory, where Salvage reads them. Programs can have the files open, and can
// commit meanwhile. Close the result, or give it to Refill, before you open dir.
//
// Where the disk does not give a block, the copy has a text that Salvage takes
// for a damaged page. The error is nil then, also when the disk gives nothing of
// the log, because the database can have most of the rows. When it gives nothing
// of the database, that is an error. SetAside can run again with the same to.
func SetAside(ctx context.Context, dir, to string) (a *Aside, err error) {
	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("copying the damaged database in %s: %w", dir, err), a.Close())
			a = nil
		}
	}()
	if err := os.MkdirAll(to, 0o700); err != nil {
		return nil, err
	}
	if _, err := regular(filepath.Join(dir, FileName)); err != nil {
		return nil, err
	}
	if a, err = hold(ctx, dir); err != nil {
		return a, err
	}
	later := int64(0)
	a.Unreadable.Database, err = copyFile(ctx, filepath.Join(dir, FileName), filepath.Join(to, FileName))
	if err != nil {
		return a, err
	}
	logs, err := laterLogs(dir)
	if err != nil {
		return a, err
	}
	for _, log := range logs {
		bytes, err := copyFile(ctx, log, filepath.Join(to, filepath.Base(log)))
		if err != nil && !errors.Is(err, errNoBlock) {
			return a, err
		}
		later += bytes
	}
	err = a.copyLog(ctx, filepath.Join(to, FileName+"-wal"))
	a.Unreadable.Log += later
	return a, err
}

// Unreadable is how many bytes of a damaged copy the disk did not give.
type Unreadable struct{ Database, Log int64 }

// findUnreadable finds the blocks that SetAside could not copy, or in the files
// themselves those that the disk does not give now.
func findUnreadable(dir string, failed *unread, inPlace bool) (u Unreadable) {
	for name, found := range map[string]*int64{FileName: &u.Database, FileName + "-wal": &u.Log} {
		f, err := openRegular(filepath.Join(dir, name), os.O_RDONLY)
		if err != nil {
			continue // Salvage opens the file again, and has the error.
		}
		defer f.Close()
		start := make([]byte, blockSize)
		for at := int64(0); ; at += blockSize {
			n, err := keptFile{f}.ReadAt(start, at)
			if diskFailed(err) {
				failed.disk(err)
				if inPlace {
					*found += blockSize
				}
				continue
			}
			if n > 0 && isUnreadable(start[:n], at) {
				*found += int64(n)
			}
			if err != nil {
				break
			}
		}
	}
	return u
}

func copyFile(ctx context.Context, from, to string) (unreadable int64, err error) {
	in, err := openRegular(from, os.O_RDONLY)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return 0, err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	unreadable, err = copyBlocks(ctx, keptFile{in}, info.Size(), keptFile{out})
	if err != nil && !errors.Is(err, errNoBlock) {
		return unreadable, err
	}
	return unreadable, errors.Join(err, keptFile{out}.Sync())
}

// blockSize is what the kernel reads at least, and the size of a page.
const blockSize = pageSize

// unreadableBlock takes the place of a block that the disk did not give. Zeros
// would look like the contents of a large value, and a row without a checksum
// would then come back with them.
var unreadableBlock = bytes.Repeat([]byte("the disk did not give this block\n"), blockSize/32)[:blockSize]

func isUnreadable(p []byte, at int64) bool {
	inBlock := at % blockSize
	return inBlock+int64(len(p)) <= blockSize && bytes.Equal(p, unreadableBlock[inBlock:inBlock+int64(len(p))])
}

var errNoBlock = errors.New("the disk gives nothing of the file")

// copyBlocks leaves out the blocks that the disk does not give, and returns how
// many bytes those are. When it gives not one block, the error is errNoBlock.
func copyBlocks(ctx context.Context, in io.ReaderAt, size int64, out io.WriterAt) (unreadable int64, err error) {
	var bad []int64
	var why error
	buffer := make([]byte, 256*blockSize)
	for at := int64(0); at < size; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := in.ReadAt(buffer[:min(int64(len(buffer)), size-at)], at)
		if _, err := out.WriteAt(buffer[:n], at); err != nil {
			return 0, err
		}
		at += int64(n)
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			size = at
		case isBadBlock(err):
			at -= at % blockSize
			bad, why = append(bad, at), err
			at += blockSize
		default:
			return 0, err
		}
	}
	for _, at := range bad {
		// Some disks give a block at the second try, and the old file can be gone soon.
		block := buffer[:min(blockSize, size-at)]
		if n, _ := in.ReadAt(block, at); n == len(block) {
			if _, err := out.WriteAt(block, at); err != nil {
				return 0, err
			}
			continue
		}
		n, err := out.WriteAt(unreadableBlock[:len(block)], at)
		if err != nil {
			return 0, err
		}
		unreadable += int64(n)
	}
	if len(bad) > 0 && unreadable == size {
		return unreadable, fmt.Errorf("%w: %w", errNoBlock, why)
	}
	return unreadable, nil
}

// isBadBlock is about one place on the disk, so the next block can be good.
func isBadBlock(err error) bool {
	return errors.Is(err, unix.EIO) || errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EUCLEAN)
}
