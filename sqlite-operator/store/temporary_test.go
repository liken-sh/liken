package store

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// A temporary file does the same in memory, on the disk, and where the disk does not take
// it. Only the size of the file says which of them it is.
func TestATemporaryFileIsAFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, dir := range map[string]string{"on the disk": t.TempDir(), "without a disk": filepath.Join(t.TempDir(), "gone")} {
		t.Run(name, func(t *testing.T) {
			f := &temporaryFile{dir: dir}
			want, err := os.CreateTemp(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			defer want.Close()
			r := rand.New(rand.NewPCG(1, 2))
			for i := range 400 {
				at, p := r.Int64N(int64(i+1)*mostTemporary/200), make([]byte, r.IntN(50_000))
				switch r.IntN(10) {
				case 0:
					size, err := f.Size()
					if err := errors.Join(err, f.Truncate(size/2), want.Truncate(size/2)); err != nil {
						t.Fatal(err)
					}
				case 1, 2, 3, 4:
					q := make([]byte, len(p))
					n, err := f.ReadAt(p, at)
					m, wrong := want.ReadAt(q, at)
					if n != m || !bytes.Equal(p, q) || !errors.Is(err, wrong) || wrong != nil && wrong != io.EOF {
						t.Fatalf("step %d: a read gave %d bytes and %v, want %d and %v", i, n, err, m, wrong)
					}
				default:
					p[0] = byte(i)
					if _, err := f.WriteAt(p, at); err != nil {
						t.Fatal(err)
					}
					if _, err := want.WriteAt(p, at); err != nil {
						t.Fatal(err)
					}
				}
			}
			info, err := want.Stat()
			if err != nil {
				t.Fatal(err)
			}
			if size, err := f.Size(); err != nil || size != info.Size() {
				t.Errorf("it has %d bytes and the error %v, want %d", size, err, info.Size())
			}
			if onDisk := f.file != nil; onDisk != (name == "on the disk") {
				t.Errorf("on the disk is %t", onDisk)
			}
			if files, _ := os.ReadDir(dir); len(files) != 0 {
				t.Errorf("a program sees %v", files)
			}
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// These need the largest temporary files that the store makes: an index over all rows, and
// the new numbers after a contradiction.
func TestLargeTemporaryFiles(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const rows = 60_000
	dir := t.TempDir()
	s := restartedWith(t, dir, testBoot, small)
	must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60000)
		INSERT INTO t SELECT hex(randomblob(40)), hex(randomblob(40)) FROM n`)
	if err := errors.Join(s.inUpdate(func(tx *tx) error { return tx.repairCounter(0) }), s.Close()); err != nil {
		t.Fatal(err)
	}
	s = restartedWith(t, dir, testBoot, small+`; CREATE INDEX by_a ON t(a, k)`)
	if n := count(t, program(t, dir), `SELECT count(*) FROM t INDEXED BY by_a WHERE a > ''`); n != rows {
		t.Errorf("the index has %d of %d rows", n, rows)
	}
	if err := errors.Join(s.Check(), s.Close()); err != nil {
		t.Error(err)
	}
}

// Without a disk, a file that would take all the memory is an error for SQLite, and the
// agent goes on.
func TestATemporaryFileThatIsTooLarge(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	f := &temporaryFile{dir: filepath.Join(t.TempDir(), "gone")}
	if _, err := f.WriteAt([]byte("x"), mostWithoutDisk); !errors.Is(err, sqlite3.FULL) {
		t.Errorf("got the error %v", err)
	}
	if size, err := f.Size(); size != 0 || err != nil {
		t.Errorf("the file has %d bytes, %v", size, err)
	}
}
