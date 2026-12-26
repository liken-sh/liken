package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// badDisk does not give some blocks. Like the kernel, it gives what is before
// the first of them.
type badDisk struct {
	data []byte
	bad  []int64
	err  error
}

func (d badDisk) ReadAt(p []byte, at int64) (int, error) {
	end := min(at+int64(len(p)), int64(len(d.data)))
	for block := at / blockSize; block*blockSize < end; block++ {
		if slices.Contains(d.bad, block) {
			return copy(p, d.data[at:max(at, block*blockSize)]), d.err
		}
	}
	return bytes.NewReader(d.data).ReadAt(p, at)
}

func TestACopyOfAFileWithUnreadableBlocks(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	data := bytes.Repeat([]byte("0123456789abcdef"), 5<<20/16)
	data = data[:len(data)-100] // The last block is not full.
	last := int64(len(data)-1) / blockSize
	every := make([]int64, last+1)
	for i := range every {
		every[i] = int64(i)
	}
	for _, c := range []struct {
		name string
		disk badDisk
		want int64
		err  error
	}{
		{"none", badDisk{data, nil, nil}, 0, nil},
		{"an empty file", badDisk{nil, nil, nil}, 0, nil},
		{"the first one", badDisk{data, []int64{0}, unix.EIO}, blockSize, nil},
		{"two together", badDisk{data, []int64{5, 6}, unix.EIO}, 2 * blockSize, nil},
		{"on both sides of a large read", badDisk{data, []int64{255, 256, 511}, unix.EIO}, 3 * blockSize, nil},
		{"the last one", badDisk{data, []int64{last}, unix.EIO}, blockSize - 100, nil},
		{"the only one", badDisk{data[:blockSize], []int64{0}, unix.EIO}, blockSize, unix.EIO},
		{"every one", badDisk{data, every, unix.EIO}, int64(len(data)), unix.EIO},
		{"an error of another kind", badDisk{data, []int64{5}, unix.EBADF}, 0, unix.EBADF},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			to := filepath.Join(t.TempDir(), "copy")
			out, err := os.Create(to)
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			unreadable, err := copyBlocks(t.Context(), c.disk, int64(len(c.disk.data)), out)
			if unreadable != c.want || !errors.Is(err, c.err) {
				t.Fatalf("%d bytes were unreadable, want %d, and the error is %v", unreadable, c.want, err)
			}
			if err != nil {
				return
			}
			got, err := os.ReadFile(to)
			if err != nil || len(got) != len(c.disk.data) {
				t.Fatalf("the copy has %d bytes, want %d: %v", len(got), len(c.disk.data), err)
			}
			for at := 0; at < len(got); at += blockSize {
				end := min(at+blockSize, len(got))
				bad := slices.Contains(c.disk.bad, int64(at/blockSize))
				if isUnreadable(got[at:end], int64(at)) != bad || !bad && !bytes.Equal(got[at:end], c.disk.data[at:end]) {
					t.Fatalf("the block at %d is wrong", at)
				}
			}
		})
	}
}

// A full disk is another problem than a bad one. The agent makes room, and tries
// again.
func TestACopyThatDoesNotFit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	out, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer out.Close()
	data := make([]byte, 10*blockSize)
	if _, err := copyBlocks(t.Context(), badDisk{data, []int64{3}, unix.EIO}, int64(len(data)), out); !errors.Is(err, unix.ENOSPC) {
		t.Errorf("got the error %v", err)
	}
}

// setAsideFrom copies the named files in dir as from a disk with bad blocks.
func setAsideFrom(t *testing.T, dir string, bad map[string][]int64) string {
	t.Helper()
	aside := t.TempDir()
	files := contents(t, dir)
	for name, blocks := range bad {
		text := files[name]
		out, err := os.Create(filepath.Join(aside, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := copyBlocks(t.Context(), badDisk{[]byte(text), blocks, unix.EIO}, int64(len(text)), out); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return aside
}

// The value has pages of its own, and the last one is only contents. The row has
// no checksum yet, so nothing but the page itself says that it is gone.
func TestSalvageInventsNoContents(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const large = `replace(hex(zeroblob(5000)), '0', 'y')`
	dir := t.TempDir()
	s := openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('large', `+large+`)`)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	file := contents(t, dir)[FileName]
	for _, c := range []struct {
		name  string
		aside func(t *testing.T, page int64) string
	}{
		{"the disk does not give it", func(t *testing.T, page int64) string {
			return setAsideFrom(t, dir, map[string][]int64{FileName: {page * testPage / blockSize}})
		}},
		{"the file ends before it", func(t *testing.T, page int64) string {
			aside := t.TempDir()
			if err := os.WriteFile(filepath.Join(aside, FileName), []byte(file[:page*testPage]), 0o600); err != nil {
				t.Fatal(err)
			}
			return aside
		}},
		{"the file ends in it", func(t *testing.T, page int64) string {
			aside := t.TempDir()
			if err := os.WriteFile(filepath.Join(aside, FileName), []byte(file[:page*testPage+testPage/2]), 0o600); err != nil {
				t.Fatal(err)
			}
			return aside
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pages := 0
			for page := int64(1); page*testPage < int64(len(file)); page++ {
				if !strings.Contains(file[page*testPage:(page+1)*testPage], "yyyyyyyy") {
					continue
				}
				pages++
				new := t.TempDir()
				result, err := Salvage(t.Context(), c.aside(t, page), openStore(t, new, small))
				if err != nil {
					t.Fatal(err)
				}
				if n := count(t, program(t, new), `SELECT count(*) FROM t WHERE a IS NOT `+large); n != 0 {
					t.Errorf("without page %d, the value came back with other contents: %+v", page+1, result)
				}
			}
			if pages < 3 {
				t.Errorf("the value is on %d pages", pages)
			}
		})
	}
}

// SetAside itself has no bad disk in a test, so this is the rest of it.
func TestSetAsideCopiesBothFiles(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, aside := t.TempDir(), t.TempDir()
	openStore(t, dir, small)
	must(t, program(t, dir), `INSERT INTO t VALUES ('one', 'x')`)
	a, err := SetAside(t.Context(), dir, aside)
	if err != nil || a.Unreadable != (Unreadable{}) || a.Close() != nil {
		t.Fatalf("got %+v and the error %v", a, err)
	}
	from, to := contents(t, dir), contents(t, aside)
	for _, name := range []string{FileName, FileName + "-wal"} {
		if from[name] != to[name] {
			t.Errorf("the copy of %s is another one", name)
		}
	}
}
