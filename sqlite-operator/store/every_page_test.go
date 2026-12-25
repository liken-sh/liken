package store

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

var (
	pageBits = flag.Int("page.bits", 2, "how many bits a test flips in the page of each table and index")
	pageSeed = flag.Uint64("page.seed", 0, "the seed that picks those bits")
)

// TestABitOfEveryPageIsRepaired flips bits in the pages of the file. An UPDATE
// also moves the entries of the indexes, and a fault of a disk does not. The
// rules are those of TestABitOfEverySyncTableIsRepaired. The agent also checks
// each table with its indexes about once a day, so a rule may stay broken until
// then when that check finds the damage. An early answer is wrong even then.
func TestABitOfEveryPageIsRepaired(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newHistory(t)
	roots := p.roots("a")
	p.close()
	for i, name := range slices.Sorted(maps.Keys(roots)) {
		for n := range *pageBits {
			t.Run(fmt.Sprintf("%s %d", name, n), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(*pageSeed, uint64(i)<<32|uint64(n)))
				if at, why := flipPage(t, name, n, r); why != "" {
					t.Errorf("bit %d of byte %d of the page: %.300s", at%8, at/8, why)
				}
			})
		}
	}
}

// roots has the first page of each table and index.
func (p *pair) roots(name string) map[string]int64 {
	roots := map[string]int64{"sqlite_schema": 1}
	p.must(each(p.n[name].program, func(r *sqlite3.Stmt) error { roots[r.ColumnText(0)] = r.ColumnInt64(1); return nil },
		`SELECT name, rootpage FROM sqlite_schema WHERE rootpage > 0`))
	return roots
}

// flipPage flips one bit while the copy is closed, and opens it again in the
// same boot or in another one.
func flipPage(t *testing.T, name string, n int, r *rand.Rand) (at int, why string) {
	p := newHistory(t)
	defer p.close()
	root := p.roots("a")[name]
	if _, err := p.n["a"].store.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	p.stop("a")
	path := filepath.Join(p.n["a"].dir, FileName)
	// Every page is in the database. The log would hide the damage.
	p.must(errors.Join(os.Remove(path+"-wal"), os.Remove(path+"-shm")))
	file, err := os.ReadFile(path)
	p.must(err)
	pages := leaves(file, root)
	page := file[(pages[n%len(pages)]-1)*pageSize:][:pageSize]
	used := usedBytes(page)
	at = used[r.IntN(len(used))]*8 + r.IntN(8)
	page[at/8] ^= 1 << (at % 8)
	p.must(os.WriteFile(path, file, 0o666))

	boot := []string{"another boot", "a third boot"}[n%2] // newHistory ends in the first one
	switch err := p.again("a", boot); {
	case errors.Is(err, ErrDamaged):
		return at, ""
	case err != nil && (name == "sqlite_schema" || name == "liken_copy"):
		// The file no longer says what it is, or its schema is another one that
		// SQLite reads. Nothing proves that this is damage, so the file stays as
		// it is, and a person decides.
		return at, ""
	case err != nil:
		why = fmt.Sprintf("the copy does not open: %v", err)
	default:
		why = p.afterFlip()
	}
	if name == "sqlite_schema" && strings.HasPrefix(why, "a program cannot write") {
		return at, "" // the definition of a table is another one, and the program sees it
	}
	// No checksum covers an edit before the agent reads it. Damage in the page of
	// the table can change the edit itself, and the peers then have that.
	early := why == answeredTooEarly && name != "t"
	if why != "" && !early && checkFindsDamage(t, path) {
		return at, ""
	}
	return at, why
}

// usedBytes are the places in a page that SQLite reads: the header, the pointers
// to the cells, and the cells.
func usedBytes(page []byte) (all []int) {
	header := 0
	if string(page[:15]) == "SQLite format 3" {
		header = 100
	}
	pointers := header + 8 + 2*int(binary.BigEndian.Uint16(page[header+3:]))
	cells := int(binary.BigEndian.Uint16(page[header+5:]))
	for i := range page {
		if i < pointers || i >= cells {
			all = append(all, i)
		}
	}
	return all
}

// checkFindsDamage runs the check of the agent, which includes the indexes.
func checkFindsDamage(t *testing.T, path string) (found bool) {
	t.Helper()
	c, err := sqlite3.OpenFlags(path, sqlite3.OPEN_READONLY)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	err = orOutOfMemory(func() error {
		return each(c, func(r *sqlite3.Stmt) error { found = found || r.ColumnText(0) != "ok"; return nil }, `PRAGMA integrity_check`)
	})
	return found || errors.Is(damage(err), ErrDamaged)
}
