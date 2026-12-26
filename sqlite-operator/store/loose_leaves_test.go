package store

import (
	"bytes"
	"encoding/binary"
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

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// inner lists the pages above the leaves of a tree.
func inner(file []byte, number int64) (all []int64) {
	page := file[(number-1)*testPage : number*testPage]
	if page[0] != indexInterior && page[0] != tableInterior {
		return nil
	}
	all = append(all, number)
	for i := range int(binary.BigEndian.Uint16(page[3:])) {
		all = append(all, inner(file, int64(binary.BigEndian.Uint32(page[binary.BigEndian.Uint16(page[12+2*i:]):])))...)
	}
	return append(all, inner(file, int64(binary.BigEndian.Uint32(page[8:])))...)
}

var innerRows = flag.Int("inner.rows", 200, "the most rows of each table in the test that damages each page above the leaves")

// Each page above the leaves is damaged in turn, and then several together, as one
// bad place on the disk can do. Every sealed row whose leaf is whole comes back.
// An edit without a checksum does not, and Salvage counts those that it saw.
func TestSalvageWithoutTheWayToTheLeaves(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, rows := range []int{40, *innerRows, oldRows} {
		w := copyOfWreck(t, rows)
		file, err := os.ReadFile(filepath.Join(w.dir, FileName))
		if err != nil {
			t.Fatal(err)
		}
		whole, _ := salvageWreck(t, w)
		if !whole.ContentsKnown {
			t.Fatalf("the contents of a whole file are not known: %+v", whole)
		}
		pages := map[string][]int64{}
		for name, root := range w.roots {
			if name == "sqlite_schema" {
				continue
			}
			for _, page := range inner(file, root) {
				// With all the rows, one tree has a page between its root and the leaves.
				if rows == oldRows && rows != *innerRows && (page == root || name != "w") {
					continue
				}
				pages["every tree"] = append(pages["every tree"], page)
				if slices.Contains([]string{"t", "liken_sync_t", "w", "liken_sync_w"}, name) {
					pages[fmt.Sprint(name, " ", page)] = []int64{page}
					pages["both trees of "+name[len(name)-1:]] = append(pages["both trees of "+name[len(name)-1:]], page)
				}
			}
		}
		pages["every tree, and the schema"] = append([]int64{1}, pages["every tree"]...)
		for name, broken := range pages {
			if rows == oldRows && rows != *innerRows && name != "every tree" {
				continue
			}
			t.Run(fmt.Sprint(rows, " rows, ", name), func(t *testing.T) {
				t.Parallel()
				w := copyOfWreck(t, rows)
				onThem := 0 // The trees of w have rows on the pages above the leaves, too.
				for _, page := range broken {
					if file[(page-1)*testPage] == indexInterior {
						onThem += int(binary.BigEndian.Uint16(file[(page-1)*testPage+3:]))
					}
					breakFile(t, w.dir, (page-1)*testPage, 60)
				}
				found, got := salvageWreck(t, w)
				missing, unsent := 0, 0
				for key, row := range w.rows {
					if _, ok := got[key]; ok {
						continue
					}
					if row.Version.N > int64(2*rows) {
						unsent++
					} else {
						missing++
					}
				}
				t.Logf("%d of %d rows; %d sealed ones, of %d on those pages, and %d unsent ones are missing, LeftOut %d", len(got), len(w.rows), missing, onThem, unsent, found.LeftOut)
				if missing > onThem || found.ContentsKnown && found.Contents == whole.Contents || found.LeftOut > unsent || found.LeftOut < unsent-onThem && !found.GuessedSchema || len(found.Problems) == 0 {
					t.Errorf("got %+v", found)
				}
			})
		}
	}
}

// salvageWreck also checks that nothing came back that the copy did not have.
func salvageWreck(t *testing.T, w *wreck) (Salvaged, map[string]replica.Row) {
	t.Helper()
	into := openStore(t, t.TempDir(), salvageSchema)
	found, err := Salvage(t.Context(), w.dir, into)
	if err != nil {
		t.Fatal(err)
	}
	got := every(t, into)
	for key, row := range got {
		if row.Sum() != w.rows[key].Sum() {
			t.Fatalf("got %+v, want %+v", row, w.rows[key])
		}
	}
	return found, got
}

// The pages are well formed, and the check of SQLite without the indexes finds
// nothing. The key in the index of the table is wrong, and the one in the index of
// its versions too. A broken log can also have an earlier version, to which its own
// pages of the indexes lead.
func TestSalvageOfARowThatNoIndexLeadsTo(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name  string
		seal  bool
		log   bool
		wrong []string
	}{
		{"one index", true, false, []string{"sqlite_autoindex_t_1"}},
		{"both indexes", true, false, []string{"sqlite_autoindex_t_1", "sqlite_autoindex_liken_sync_t_1"}},
		{"both indexes, not sealed", false, false, []string{"sqlite_autoindex_t_1", "sqlite_autoindex_liken_sync_t_1"}},
		{"both indexes, and a log", true, true, []string{"sqlite_autoindex_t_1", "sqlite_autoindex_liken_sync_t_1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 122)
				INSERT INTO t SELECT format('shared-%03d-', i) || replace(hex(zeroblob(50)), '0', 'x'), i FROM n`)
			if c.seal {
				sealAll(t, s)
			}
			log := contents(t, dir)[FileName+"-wal"]
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); UPDATE t SET a = 'new' WHERE rowid = 50`)
			if c.seal {
				sealAll(t, s)
			}
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			if _, err := SetAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(aside, FileName)
			file, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, index := range c.wrong {
				for _, page := range leaves(file, int64(count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = '`+index+`'`))) {
					if at := bytes.Index(file[(page-1)*testPage:page*testPage], []byte("shared-050-x")); at >= 0 {
						file[(page-1)*testPage+int64(at)+11] = 'y'
					}
				}
			}
			if err := os.WriteFile(path, file, 0o600); err != nil {
				t.Fatal(err)
			}
			if c.log {
				damaged := strings.Replace(log[len(log)-testFrame:], "shared", "?", 1)
				if err := os.WriteFile(path+"-wal", []byte(log+damaged), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			new := t.TempDir()
			into := openStore(t, new, small)
			found, err := Salvage(t.Context(), aside, into)
			if err != nil || found.Rows < 122 || len(changes(t, into, 0)) != 122 {
				t.Errorf("got %+v and the error %v", found, err)
			}
			if n := count(t, program(t, new), `SELECT count(*) FROM t WHERE k LIKE 'shared-050-%' AND a = 'new'`); n != 1 {
				t.Errorf("%d new versions of the row came back: %+v", n, found)
			}
			if c.seal && !c.log && len(c.wrong) == 2 && !strings.Contains(fmt.Sprint(found.Problems), "1 rows") {
				t.Errorf("the problems are %q", found.Problems)
			}
		})
	}
}

// Freed pages keep the rows that were on them. Here they have an older version of
// each row, a row that is deleted now, and the rows of a table with the same
// columns. The newest version wins, and a deletion that only this file has too. It
// can also be in the log.
func TestSalvageOfOldLeaves(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const twins = `CREATE TABLE a (k TEXT NOT NULL PRIMARY KEY, x TEXT); CREATE TABLE b (k TEXT NOT NULL PRIMARY KEY, x TEXT)`
	for name, later := range map[string]string{
		"without a log": ``,
		"with a log":    `UPDATE a SET x = 'later' WHERE rowid BETWEEN 50 AND 60; DELETE FROM a WHERE rowid BETWEEN 70 AND 80`,
	} {
		t.Run(name, func(t *testing.T) {
			dir, aside := t.TempDir(), t.TempDir()
			s := openStore(t, dir, twins)
			p := program(t, dir)
			must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200) INSERT INTO a SELECT 'key' || i, hex(randomblob(400)) FROM n;
				INSERT INTO b SELECT k, hex(randomblob(400)) FROM a`)
			sealAll(t, s)
			must(t, p, `UPDATE a SET x = 'short'; DELETE FROM a WHERE rowid % 3 = 0; DELETE FROM b WHERE rowid > 20`)
			sealAll(t, s)
			if free := count(t, p, `PRAGMA freelist_count`); free < 20 {
				t.Fatalf("only %d pages are free, so this tests little", free)
			}
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			must(t, p, later)
			sealAll(t, s)
			want := every(t, s)
			if _, err := SetAside(t.Context(), dir, aside); err != nil {
				t.Fatal(err)
			}
			var roots []int64
			if err := each(p, func(row *sqlite3.Stmt) error { roots = append(roots, row.ColumnInt64(0)); return nil },
				`SELECT rootpage FROM sqlite_schema WHERE tbl_name IN ('a', 'b', 'liken_sync_a', 'liken_sync_b') AND rootpage > 0`); err != nil {
				t.Fatal(err)
			}
			for _, root := range roots {
				breakFile(t, aside, (root-1)*testPage, 60)
			}
			into := openStore(t, t.TempDir(), twins)
			found, err := Salvage(t.Context(), aside, into)
			if err != nil {
				t.Fatal(err)
			}
			got := every(t, into)
			for key, row := range got {
				if row.Sum() != want[key].Sum() {
					t.Errorf("got %+v, want %+v", row, want[key])
				}
			}
			if lost := lostIn(t, into); len(got) != len(want) || len(lost) > 0 {
				t.Errorf("%d rows came back, want %d, and the lost records are %v: %+v", len(got), len(want), lost, found)
			}
		})
	}
}

var looseSeeds = flag.Int("loose.seeds", 5, "how many files with random bytes below a damaged page to salvage")

// Every tree is broken, so each leaf is tried for each table, and a part of the
// leaves has random bytes, or bytes of another page.
func TestSalvageOfRandomLeaves(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for seed := range *looseSeeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			w := copyOfWreck(t, 200)
			path := filepath.Join(w.dir, FileName)
			file, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := rand.New(rand.NewPCG(uint64(seed), 9))
			size := int64(len(file)) / testPage
			for _, name := range slices.Sorted(maps.Keys(w.roots)) {
				if root := w.roots[name]; root > 1 {
					clear(file[(root-1)*testPage:][:60])
				}
			}
			for range size / 2 {
				page := file[(1+r.Int64N(size-1))*testPage:][:testPage]
				from := 8 + r.IntN(testPage-8)
				length := min(testPage-from, 1+r.IntN(200))
				if r.IntN(2) == 0 {
					copy(page[from:from+length], file[(1+r.Int64N(size-1))*testPage+int64(from):])
					continue
				}
				for i := range length {
					page[from+i] = byte(r.Uint32())
				}
			}
			if err := os.WriteFile(path, file, 0o600); err != nil {
				t.Fatal(err)
			}
			found, got := salvageWreck(t, w)
			unsent := 0
			for key, row := range w.rows {
				if _, ok := got[key]; !ok && row.Version.N > 400 {
					unsent++
				}
			}
			if t.Logf("%d of %d rows, LeftOut %d of %d", len(got), len(w.rows), found.LeftOut, unsent); found.LeftOut > unsent {
				t.Errorf("Salvage counts %d edits, and %d did not come back", found.LeftOut, unsent)
			}
		})
	}
}
