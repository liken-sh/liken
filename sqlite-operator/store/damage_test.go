package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// breakFile writes over a part of the database file, as a bad disk does.
func breakFile(t *testing.T, dir string, at, size int64) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, FileName), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	garbage := make([]byte, size)
	for i := range garbage {
		garbage[i] = 0xa5
	}
	if _, err := f.WriteAt(garbage, at); err != nil {
		t.Fatal(err)
	}
}

func TestADamagedFileIsRefilledInPlace(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name     string
		at, size int64
	}{
		{"the first page", 0, 4096},
		{"the header only", 0, 100},
		{"the pages after the first", 4096, 40 * 4096},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			holder := program(t, dir)
			must(t, holder, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000) INSERT INTO t SELECT i, hex(randomblob(50)) FROM n`)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			// The next commit starts the log again, so the damage is not
			// hidden by pages in the log.
			must(t, holder, `INSERT INTO t VALUES ('last', 'x')`)
			breakFile(t, dir, c.at, c.size)
			if _, err := Open(t.Context(), Options{Dir: dir, BootID: "boot-2"}); !errors.Is(err, ErrDamaged) {
				t.Fatalf("opening the damaged file gave the error %v", err)
			}

			from := openStore(t, other, small)
			must(t, program(t, other), `INSERT INTO t VALUES ('from a peer', 'y')`)
			if err := Refill(t.Context(), dir, "boot-2", from, nil); err != nil {
				t.Fatal(err)
			}
			// The connection from before the damage reads the new contents
			// and writes to the same file as everybody else.
			if n := count(t, holder, `SELECT count(*) FROM t WHERE k = 'from a peer'`); n != 1 {
				t.Errorf("the old connection sees %d refilled rows", n)
			}
			must(t, holder, `INSERT INTO t VALUES ('after', 'z')`)
			again, err := Open(t.Context(), Options{Dir: dir, BootID: "boot-2"})
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if got := changes(t, again, 0); len(got) != 2 || again.HasNewSite() {
				t.Errorf("the refilled copy has %d rows, and Open gave it a new site: %t", len(got), again.HasNewSite())
			}
			if err := again.Check(); err != nil {
				t.Error(err)
			}
			checkShadow(t, holder)
		})
	}
}

func TestCheckReportsDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	c := program(t, dir)
	must(t, c, `INSERT INTO t VALUES ('one', 'x')`)
	if err := s.Check(); err != nil {
		t.Errorf("a good file: %v", err)
	}
	must(t, c, `PRAGMA writable_schema = ON; UPDATE sqlite_schema SET rootpage = (SELECT rootpage FROM sqlite_schema WHERE name = 'liken_sync_t') WHERE name = 't'; PRAGMA schema_version = 1000`)
	if err := s.Check(); !errors.Is(err, ErrDamaged) {
		t.Errorf("a broken file: %v", err)
	}
	if fmt.Sprint(damage(nil)) != "<nil>" {
		t.Error("no error became damage")
	}
}
