package store

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// runOut makes SQLite ask for more memory than the driver gives a connection.
func runOut(t replica.Tx) error {
	return t.(*tx).conn.exec(`SELECT length(randomblob(600000000))`)
}

func TestAHealthyCopyThatRanOutOfMemoryIsNotDamaged(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(runOut)
	if !errors.Is(err, ErrMemory) || errors.Is(err, ErrDamaged) {
		t.Fatalf("got the error %v, want only %v", err, ErrMemory)
	}
	if again := s.Update(func(replica.Tx) error { return nil }); !errors.Is(again, ErrMemory) {
		t.Errorf("the connection is in use again, with the error %v", again)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openStore(t, dir, small) // nothing holds the write lock
	if err := s.Update(func(replica.Tx) error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestRunningOutOfMemoryOnADamagedFileShowsTheDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	w := newWreck(t)
	s, err := Open(t.Context(), Options{Dir: w.dir, BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w.flip(t, "liken_seq_t", 3)
	if err := s.View(runOut); !errors.Is(err, ErrDamaged) || !errors.Is(err, ErrMemory) {
		t.Errorf("got the error %v, want %v and %v", err, ErrMemory, ErrDamaged)
	}
}

// The check of a damaged file can need more memory than it gets. Then nothing is
// proved, and the agent tries again.
func TestACheckWithTooLittleMemoryProvesNothing(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	w := newWreck(t)
	w.flip(t, "liken_seq_t", 3)
	if err := checkFile(t.Context(), prepared(t, w.dir), maxCheckMemory); !errors.Is(err, ErrDamaged) {
		t.Errorf("got the error %v, want %v", err, ErrDamaged)
	}
	if err := checkFile(t.Context(), prepared(t, w.dir), 1<<20); !errors.Is(err, ErrMemory) || errors.Is(err, ErrDamaged) {
		t.Errorf("with little memory, got the error %v, want only %v", err, ErrMemory)
	}
}

func TestASchemaThatNeedsTooMuchMemoryIsAnError(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	_, err := schemaWith(t.Context(), small, func(c *sqlite3.Conn, _ *Schema) ([]string, error) {
		return nil, c.Exec(`SELECT length(randomblob(600000000))`)
	})
	if !errors.Is(err, ErrMemory) {
		t.Errorf("got the error %v, want %v", err, ErrMemory)
	}
}

func TestSalvageGoesOnAfterSQLiteRanOutOfMemory(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	w := newWreck(t)
	w.claim(t, "t", 500_000_000)
	found, err := Salvage(t.Context(), w.dir, openStore(t, t.TempDir(), salvageSchema))
	if !errors.Is(err, ErrPartlyRead) || !errors.Is(err, ErrMemory) || errors.Is(err, ErrDamaged) {
		t.Fatalf("got the error %v, want %v and %v", err, ErrPartlyRead, ErrMemory)
	}
	if !slices.ContainsFunc(found.Problems, func(p string) bool { return strings.Contains(p, ErrMemory.Error()) }) {
		t.Errorf("got the problems %q, want one of the memory", found.Problems)
	}
	if found.Rows < 2*oldRows-150 || found.Lost != 1 {
		t.Errorf("got %d rows and %d lost records", found.Rows, found.Lost)
	}
}

// claim makes a row of a table say that its last column has size bytes. SQLite
// asks for the memory before it looks for the bytes.
func (w *wreck) claim(t *testing.T, table string, size uint64) {
	t.Helper()
	path := filepath.Join(w.dir, FileName)
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	leaves := w.pages[table]
	page := file[(leaves[len(leaves)/2]-1)*pageSize:][:pageSize]
	// The key is 32 bytes of text. The first cell of the content area is the
	// one with the most room after it.
	const key, header = 32, 7
	cell := page[binary.BigEndian.Uint16(page[5:]):]
	// Two bytes with the row ID come after the size of the row. The index of the
	// key has the same ID.
	id := 1
	if cell[0] >= 0x80 {
		id = 2
	}
	start := slices.Concat(varint5(header+key+size), cell[id:id+2], []byte{header, 13 + 2*key}, varint5(13+2*size))
	copy(cell, start)
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
}

// varint5 is a number of up to 35 bits as SQLite writes it, in five bytes.
func varint5(n uint64) (b []byte) {
	for shift := 28; shift > 0; shift -= 7 {
		b = append(b, byte(n>>shift)|0x80)
	}
	return append(b, byte(n)&0x7f)
}
