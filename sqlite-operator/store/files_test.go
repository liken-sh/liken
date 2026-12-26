package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// locksOn returns the lines of /proc/locks for a file, each different one once. While other
// tests take and drop locks, the kernel can give a line twice or leave one out of several
// equal ones, so their number says nothing.
func locksOn(t *testing.T, path string) []string {
	t.Helper()
	// The kernel gives the list in parts, and a lock that another process takes or
	// drops in between can hide one of these.
	last := readLocks(t, path)
	for {
		again := readLocks(t, path)
		if slices.Equal(again, last) {
			return again
		}
		last = again
	}
}

func readLocks(t *testing.T, path string) (lines []string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	all, err := os.ReadFile("/proc/locks")
	if err != nil {
		t.Fatal(err)
	}
	inode := fmt.Sprintf(":%d ", info.Sys().(*syscall.Stat_t).Ino)
	for line := range strings.Lines(string(all)) {
		if strings.Contains(line, inode) {
			lines = append(lines, line[strings.Index(line, " ")+1:])
		}
	}
	slices.Sort(lines)
	return slices.Compact(lines)
}

// prepared is the files of a copy for a function that needs no Store.
func prepared(t *testing.T, dir string) *dirFiles {
	t.Helper()
	f := &dirFiles{dir: dir}
	if err := f.prepare(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.close() })
	return f
}

// Sync uses descriptors of its own. When a process closes any descriptor of
// a file, the kernel drops its POSIX locks on it, but not its OFD locks.
func TestAClosedDescriptorDropsNoLock(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	if err := s.Update(func(replica.Tx) error {
		for _, suffix := range []string{"", "-shm"} {
			path := filepath.Join(dir, FileName) + suffix
			before := locksOn(t, path)
			if len(before) == 0 || strings.Contains(strings.Join(before, ""), "POSIX") {
				t.Errorf("%s has the locks %q, want only OFD locks", filepath.Base(path), before)
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			f.Close()
			if after := locksOn(t, path); !slices.Equal(after, before) {
				t.Errorf("%s had the locks %q, and has %q", filepath.Base(path), before, after)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSyncNoticesAReplacedFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, suffix := range []string{"", "-wal"} {
		dir := t.TempDir()
		s := openStore(t, dir, small)
		if err := os.Remove(filepath.Join(dir, FileName) + suffix); err != nil {
			t.Fatal(err)
		}
		if err := s.Sync(); !errors.Is(err, ErrReplaced) {
			t.Errorf("%q: got the error %v", suffix, err)
		}
	}
}

func TestCheckpoint(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c, reader := program(t, dir), program(t, dir)
	must(t, c, `PRAGMA wal_autocheckpoint = 0`)
	if got, err := s.Checkpoint(1); err != nil || got.Blocked {
		t.Errorf("with little in the log: %+v, %v", got, err)
	}
	write := func(times int) {
		for i := range times {
			must(t, c, fmt.Sprintf(`INSERT INTO t VALUES (hex(randomblob(16)), %d)`, i))
		}
	}
	write(20)
	if got, err := s.Checkpoint(1 << 20); err != nil || got.Done != 0 || got.Pages < 20 {
		t.Errorf("under the limit: %+v, %v", got, err)
	}
	must(t, reader, `BEGIN; SELECT count(*) FROM t`)
	write(20)
	if got, err := s.Checkpoint(1); err != nil || !got.Blocked || got.Done >= got.Pages {
		t.Errorf("with a long reader: %+v, %v", got, err)
	}
	must(t, reader, `COMMIT`)
	if got, err := s.Checkpoint(1); err != nil || got.Blocked || got.Done != got.Pages {
		t.Errorf("after the reader: %+v, %v", got, err)
	}
	size := func() int64 {
		info, err := os.Stat(filepath.Join(dir, FileName) + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := size()
	for range 20 {
		write(10)
		if _, err := s.Checkpoint(10); err != nil {
			t.Fatal(err)
		}
	}
	if after := size(); after > before {
		t.Errorf("the log grew from %d to %d bytes with regular checkpoints", before, after)
	}
}

func TestReserve(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	r := Reserve{Path: filepath.Join(t.TempDir(), "reserve"), Size: 1 << 20}
	for range 2 {
		if err := r.Keep(); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(r.Path)
	if err != nil || info.Sys().(*syscall.Stat_t).Blocks*512 < r.Size {
		t.Errorf("the reserve is %+v, %v", info, err)
	}
	for range 2 {
		if err := r.Release(); err != nil {
			t.Error(err)
		}
	}
	free, err := Free(filepath.Dir(r.Path))
	if err != nil || free <= 0 {
		t.Errorf("free is %d, %v", free, err)
	}
	gone := Reserve{Path: filepath.Join(r.Path, "gone", "reserve"), Size: 1}
	if _, err := Free(gone.Path); err == nil || gone.Keep() == nil {
		t.Errorf("a directory that does not exist has free space or a reserve: %v", err)
	}
	r.Size = 1 << 60
	if err := r.Keep(); err == nil {
		t.Error("reserved more than the disk has")
	}
	if _, err := os.Stat(r.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the failed reserve left %v", err)
	}
}
