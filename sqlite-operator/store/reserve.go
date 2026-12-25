package store

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Reserve is a file that takes space on the disk of the copies. When the
// disk is full, the agent releases it, so that the programs can still
// delete rows and the agent can still merge.
type Reserve struct {
	Path string
	Size int64
}

// Keep makes the file at its full size. It returns an error, and leaves no
// file, when the disk has no space for it.
func (r Reserve) Keep() error {
	f, err := os.OpenFile(r.Path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("making the reserve file: %w", err)
	}
	// Unlike Truncate, this takes the blocks.
	if err := unix.Fallocate(int(f.Fd()), 0, 0, r.Size); err != nil {
		return errors.Join(fmt.Errorf("reserving %d bytes in %s: %w", r.Size, r.Path, err), f.Close(), os.Remove(r.Path))
	}
	return f.Close()
}

// Release gives the space back.
func (r Reserve) Release() error {
	if err := os.Remove(r.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("releasing the reserve file: %w", err)
	}
	return nil
}

// Free is the number of bytes that a program without privileges can still
// write to the file system of path.
func Free(path string) (int64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, fmt.Errorf("reading the free space of %s: %w", path, err)
	}
	return int64(stat.Bavail) * stat.Bsize, nil
}
