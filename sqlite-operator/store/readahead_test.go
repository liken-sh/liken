package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// One sector is bad, and the kernel fails the whole block around it. Every reader
// of the store then loses one page and not 512.
func TestABadSectorCostsOnePage(t *testing.T) {
	oneGoroutine(t)
	const bad = 100
	dir, aside := t.TempDir(), t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 6000) INSERT INTO t SELECT i, hex(randomblob(200)) FROM n`)
	sealAll(t, s)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); UPDATE t SET a = 'in the log' WHERE k < '3'`)
	sealAll(t, s)
	healthy := t.TempDir()
	if err := setAside(t.Context(), dir, healthy); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{FileName, FileName + "-wal"} {
		for _, in := range []string{dir, healthy} {
			t.Run(fmt.Sprint(name, " ", in == dir), func(t *testing.T) {
				path := filepath.Join(in, name)
				defer FailReadahead(func(of string, at int64) bool { return of == path && at == 0 })()
				defer FailIO(func(op, of string, at int64) bool { return op == "read" && of == path && at == bad*blockSize })()
				if in == healthy {
					found, err := Salvage(t.Context(), healthy, openStore(t, t.TempDir(), small))
					// A bad block in the log ends it, and the older rows are in the database.
					if !errors.Is(err, ErrPartlyRead) || found.Rows < 5950 {
						t.Errorf("got %+v and the error %v", found, err)
					}
					return
				}
				a, err := SetAside(t.Context(), dir, aside)
				if err != nil || a.Unreadable.Database+a.Unreadable.Log != blockSize || a.Close() != nil {
					t.Errorf("got %+v and the error %v", a, err)
				}
				got, want := []byte(contents(t, aside)[name]), []byte(contents(t, dir)[name])
				copy(want[bad*blockSize:], unreadableBlock)
				if !bytes.Equal(got, want) {
					t.Error("the copy has other contents")
				}
			})
		}
	}
}

// SQLite reads one page, and the good ones around a bad sector fail too. Then the
// store sees every row, and the programs that read next do as well.
func TestTheStoreReadsAroundABadSector(t *testing.T) {
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) INSERT INTO t SELECT i, 'x' FROM n`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	defer FailReadahead(func(string, int64) bool { return true })()
	if n := len(changes(t, openStore(t, dir, small), 0)); n != 500 {
		t.Errorf("the store sees %d rows", n)
	}
}

// partial is a disk whose bad blocks take only a write of the whole block. The
// kernel has to read the rest of a block before it can write a part of it.
type partial struct {
	*os.File
	bad map[int64]bool
}

func (f partial) ReadAt(p []byte, at int64) (int, error) {
	for block := at / blockSize; block*blockSize < at+int64(len(p)); block++ {
		if f.bad[block] {
			return 0, unix.EIO
		}
	}
	return f.File.ReadAt(p, at)
}

func (f partial) WriteAt(p []byte, at int64) (int, error) {
	for block := at / blockSize; block*blockSize < at+int64(len(p)); block++ {
		if f.bad[block] && (at > block*blockSize || at+int64(len(p)) < (block+1)*blockSize) {
			return 0, unix.EIO
		}
	}
	n, err := f.File.WriteAt(p, at)
	for block := at / blockSize; block*blockSize < at+int64(len(p)); block++ {
		delete(f.bad, block)
	}
	return n, err
}

func TestAWriteOverABadBlock(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const size = 4*blockSize - 1000
	old := bytes.Repeat([]byte("old."), size/4)
	for _, c := range []struct {
		name      string
		at, long  int64
		bad, gone []int64
	}{
		{"in one block", blockSize + 100, 50, []int64{1}, []int64{1}},
		{"over two, the first is bad", 2*blockSize - 100, 200, []int64{1}, []int64{1}},
		{"over two, the second is bad", 2*blockSize - 100, 200, []int64{2}, []int64{2}},
		{"over three", 2*blockSize - 100, blockSize + 200, []int64{1, 2, 3}, []int64{1, 3}},
		{"the whole block", blockSize, blockSize, []int64{1}, nil},
		{"past the end", 3*blockSize + 10, blockSize + 500, []int64{3}, []int64{3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			file, err := os.Create(filepath.Join(t.TempDir(), "file"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err := file.Write(old); err != nil {
				t.Fatal(err)
			}
			disk := partial{file, map[int64]bool{}}
			for _, block := range c.bad {
				disk.bad[block] = true
			}
			new := bytes.Repeat([]byte("N"), int(c.long))
			if n, err := overwrite(disk, size, new, c.at); err != nil || n != len(new) || len(disk.bad) > 0 {
				t.Fatalf("got %d, the error %v, and the bad blocks %v", n, err, disk.bad)
			}
			want := make([]byte, max(size, c.at+c.long))
			copy(want, old)
			for _, block := range c.gone {
				copy(want[block*blockSize:min((block+1)*blockSize, int64(len(want)))], unreadableBlock)
			}
			copy(want[c.at:], new)
			got, err := os.ReadFile(file.Name())
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("the file has other contents: %v", err)
			}
		})
	}
}
