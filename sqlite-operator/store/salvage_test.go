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
	"sync"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// The two tables have the two layouts of the versions: those of t have row
// IDs, and those of w do not.
const salvageSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, x TEXT NOT NULL DEFAULT '');
CREATE TABLE w (a INTEGER NOT NULL PRIMARY KEY, x TEXT) WITHOUT ROWID;`

// oldRows is how many sealed rows each table of a wreck has.
const oldRows = 4000

// wreckRows is that number for the tests that salvage many whole files. The
// trees of a file with an eighth of the rows have the same levels, and only the
// number of their leaf pages is less. `make deep-salvage` has all of them.
var wreckRows = flag.Int("salvage.rows", oldRows/8, "how many rows each table of a damaged file has")

// wreck is a copy that was set aside, and what it had.
type wreck struct {
	old   int // the sealed rows in each table
	later int // how many of them were edited later, in each table
	dir   string
	pages map[string][]int64 // the pages of each table and index
	roots map[string]int64
	rows  map[string]replica.Row
	site  int64
}

func every(t testing.TB, s *Store) map[string]replica.Row {
	rows := map[string]replica.Row{}
	for _, c := range changes(t, s, 0) {
		rows[string(c.Key.Append(nil))] = c.Row
	}
	return rows
}

func newWreck(t *testing.T) *wreck { return copyOfWreck(t, oldRows) }

// wrecks has the file of the seed 0 for each number of rows.
var wrecks struct {
	sync.Mutex
	made map[int]*madeWreck
}

type madeWreck struct {
	*wreck
	files map[string][]byte
}

// copyOfWreck makes that file once, and gives each test files of its own.
func copyOfWreck(t *testing.T, old int) *wreck {
	t.Helper()
	wrecks.Lock()
	defer wrecks.Unlock()
	made := wrecks.made[old]
	if made == nil {
		made = &madeWreck{newWreckOf(t, 0, old), map[string][]byte{}}
		for name, data := range contents(t, made.dir) {
			made.files[name] = []byte(data)
		}
		if wrecks.made == nil {
			wrecks.made = map[int]*madeWreck{}
		}
		wrecks.made[old] = made
	}
	w := *made.wreck
	w.dir = filepath.Join(t.TempDir(), "aside")
	if err := os.Mkdir(w.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range made.files {
		if err := os.WriteFile(filepath.Join(w.dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &w
}

// newWreckOf makes the same file for the same seed: the site, the times, and the
// random contents come from it too.
func newWreckOf(t *testing.T, seed uint64, old int) *wreck {
	t.Helper()
	later := old * 3 / 40
	dir := t.TempDir()
	s := openStore(t, dir, salvageSchema)
	p := program(t, dir)
	r := rand.New(rand.NewPCG(seed, 2))
	site := int64(r.Uint64()>>1) | 1
	for _, sql := range []string{`UPDATE liken_state SET site = ?`, `UPDATE liken_sites SET site = ?`, `UPDATE liken_copy SET inode = ?`} {
		if err := s.writer.exec(sql, site); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(
		p.CreateFunction("randomblob", 1, sqlite3.INNOCUOUS, func(ctx sqlite3.Context, arg ...sqlite3.Value) {
			b := make([]byte, arg[0].Int64())
			for i := range b {
				b[i] = byte(r.Uint32())
			}
			ctx.ResultBlob(b)
		}),
		p.CreateFunction("julianday", 1, sqlite3.INNOCUOUS, func(ctx sqlite3.Context, _ ...sqlite3.Value) { ctx.ResultFloat(2461000.5) }),
	); err != nil {
		t.Fatal(err)
	}
	must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT hex(randomblob(16)), hex(randomblob(40)) FROM n`, old))
	must(t, p, `INSERT INTO w SELECT rowid * 7919 % 100003, x FROM t`)
	lost := replica.LostRecord{Row: remote("lost", 5), Day: 20000, Reason: replica.LostToLaterEdit}
	if err := s.Update(func(tx replica.Tx) error { return tx.AddLost(lost) }); err != nil {
		t.Fatal(err)
	}
	sealAll(t, s)
	if err := s.Update(func(tx replica.Tx) error {
		state, err := tx.State()
		if err != nil {
			return err
		}
		state.SealedThrough, state.HeldThrough = state.Seq, state.Seq
		return tx.SetState(state)
	}); err != nil {
		t.Fatal(err)
	}
	must(t, p, fmt.Sprintf(`UPDATE t SET x = 'unsent' WHERE rowid %% 40 < 3 AND rowid <= %d`, old))
	must(t, p, fmt.Sprintf(`DELETE FROM w WHERE a IN (SELECT a FROM w ORDER BY x LIMIT %d)`, later))
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	w := &wreck{old: old, later: later, dir: filepath.Join(t.TempDir(), "aside"), pages: map[string][]int64{}, rows: every(t, s)}
	roots := map[string]int64{"sqlite_schema": 1}
	w.roots = roots
	if err := each(p, func(row *sqlite3.Stmt) error {
		roots[row.ColumnText(0)] = row.ColumnInt64(1)
		return nil
	}, `SELECT name, rootpage FROM sqlite_schema WHERE rootpage > 0`); err != nil {
		t.Fatal(err)
	}
	if err := s.View(func(tx replica.Tx) error {
		state, err := tx.State()
		w.site = state.Site
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := setAside(t.Context(), dir, w.dir); err != nil {
		t.Fatal(err)
	}
	// Every page is in the database. The log would hide the damage.
	if err := os.Remove(filepath.Join(w.dir, FileName+"-wal")); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(w.dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	for name, root := range roots {
		w.pages[name] = leaves(file, root)
	}
	return w
}

// leaves lists the leaf pages of a table or an index.
func leaves(file []byte, number int64) (all []int64) {
	page := file[(number-1)*testPage : number*testPage]
	header := 0
	if number == 1 {
		header = 100
	}
	if kind := page[header]; kind != 2 && kind != 5 {
		return []int64{number}
	}
	for i := range int(binary.BigEndian.Uint16(page[header+3:])) {
		cell := page[binary.BigEndian.Uint16(page[header+12+2*i:]):]
		all = append(all, leaves(file, int64(binary.BigEndian.Uint32(cell)))...)
	}
	return append(all, leaves(file, int64(binary.BigEndian.Uint32(page[header+8:])))...)
}

// flip breaks count leaf pages of a table or an index, spread over it.
func (w *wreck) flip(t *testing.T, name string, count int) {
	t.Helper()
	if pages := w.pages[name]; len(pages) < count {
		t.Fatalf("%s has %d leaf pages", name, len(pages))
	}
	for _, page := range w.spread(name, count) {
		breakFile(t, w.dir, (page-1)*testPage, testPage)
	}
}

func (w *wreck) spread(name string, count int) (chosen []int64) {
	pages := w.pages[name]
	for i := range count {
		chosen = append(chosen, pages[(2*i+1)*len(pages)/(2*count)])
	}
	return chosen
}

// entries is how many rows cannot be read by key without these pages. In an
// index, that includes the entry after each page, which is on the page above:
// SQLite looks for it on the leaf first.
func (w *wreck) entries(t *testing.T, pages []int64) (count int) {
	t.Helper()
	file, err := os.ReadFile(filepath.Join(w.dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range pages {
		header := file[(page-1)*testPage:]
		count += int(binary.BigEndian.Uint16(header[3:]))
		if header[0] == 10 {
			count++
		}
	}
	return count
}

// flips breaks three leaf pages of each, and leaves one of a small index.
func flips(names ...string) func(*testing.T, *wreck) {
	return func(t *testing.T, w *wreck) {
		for _, name := range names {
			w.flip(t, name, min(3, len(w.pages[name])-1))
		}
	}
}

func TestSalvage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	testSalvage(t, *wreckRows, "")
	// With fewer rows, these pass also when no scan goes on after a damaged page.
	if *wreckRows < 1000 {
		t.Run("1000 rows", func(t *testing.T) { testSalvage(t, 1000, "each of them") })
	}
}

// testSalvage damages a file in each way whose name ends with only.
func testSalvage(t *testing.T, rows int, only string) {
	all := 2 * rows
	whole := copyOfWreck(t, rows)
	on := func(name string, count int) int { return whole.entries(t, whole.spread(name, count)) }
	// A row of t needs one of the two indexes of its key. Both have the same
	// order, so the same rows are on the broken pages.
	each := on("t", 3) + on("liken_sync_t", 3) + on("sqlite_autoindex_t_1", 3)
	// A deleted row of w needs the place where it was in w, and an index that
	// also has its key.
	deleted := whole.later
	// The new pages of an edit are at the end of the file. No page above a
	// leaf is there, except that a small page above some leaves can be, with rows of its own.
	info, err := os.Stat(filepath.Join(whole.dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	end := info.Size() * 9 / 10
	cut := deleted
	if testPage < DefaultPageSize {
		cut += 10
	}
	for _, name := range []string{"t", "liken_sync_t", "w", "liken_sync_w"} {
		cut += whole.entries(t, slices.DeleteFunc(slices.Clone(whole.pages[name]), func(page int64) bool { return page*testPage <= end }))
	}
	for _, c := range []struct {
		name string
		harm func(*testing.T, *wreck)
		most int // how many of the rows can be lost
		// guessed is whether the schema had to be guessed.
		guessed bool
	}{
		{"nothing", func(*testing.T, *wreck) {}, 0, false},
		{"a page of the table", func(t *testing.T, w *wreck) { w.flip(t, "t", 1) }, on("t", 1), false},
		{"three pages of the table", func(t *testing.T, w *wreck) { w.flip(t, "t", 3) }, on("t", 3), false},
		{"pages of the index of the key", func(t *testing.T, w *wreck) { w.flip(t, "sqlite_autoindex_t_1", 3) }, 0, false},
		{"three pages of its versions", flips("liken_sync_t"), on("liken_sync_t", 3), false},
		{"pages of the index of the key of its versions", flips("sqlite_autoindex_liken_sync_t_1"), 0, false},
		{"pages of the index on the counter", flips("liken_seq_t"), 0, false},
		{"pages of the index on the leaf", flips("liken_leaf_t"), 0, false},
		{"pages of each of them", flips("t", "sqlite_autoindex_t_1", "liken_sync_t", "sqlite_autoindex_liken_sync_t_1", "liken_seq_t", "liken_leaf_t"), each, false},
		{"integer key, three pages of the table", flips("w"), on("w", 3) + deleted, false},
		{"integer key, three pages of its versions", flips("liken_sync_w"), on("liken_sync_w", 3), false},
		{"integer key, pages of the index on the counter", flips("liken_seq_w"), 0, false},
		{"integer key, pages of the index on the leaf", flips("liken_leaf_w"), 0, false},
		{"integer key, pages of each of them", flips("w", "liken_sync_w", "liken_seq_w", "liken_leaf_w"), on("w", 3) + on("liken_sync_w", 3) + deleted, false},
		{"the sites", func(t *testing.T, w *wreck) { w.flip(t, "liken_sites", 1) }, 0, false},
		{"the schema of the first page", func(t *testing.T, w *wreck) { breakFile(t, w.dir, 0, testPage) }, 0, true},
		{"every page of the schema", func(t *testing.T, w *wreck) { w.flip(t, "sqlite_schema", len(w.pages["sqlite_schema"])) }, 0, true},
		{"the end of the file", func(t *testing.T, w *wreck) {
			if err := os.Truncate(filepath.Join(w.dir, FileName), end); err != nil {
				t.Fatal(err)
			}
		}, cut, false},
	} {
		if !strings.HasSuffix(c.name, only) {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := copyOfWreck(t, rows)
			c.harm(t, w)
			before := contents(t, w.dir)
			s := openStore(t, t.TempDir(), salvageSchema)
			found, err := Salvage(t.Context(), w.dir, s)
			if err != nil {
				t.Fatal(err)
			}
			got := every(t, s)
			unsentBack := 0
			for key, row := range got {
				if row.Sum() != w.rows[key].Sum() {
					t.Fatalf("the row came back as %+v and was %+v", row, w.rows[key])
				}
				if row.Version.Site == w.site && row.Version.N > int64(all) {
					unsentBack++
				}
			}
			t.Logf("%s: %d of %d rows (at most %d lost) and %d of %d unsent edits came back, and %d keys were seen; lost records %d, sites %d, guessed %t", c.name, len(got), len(w.rows), c.most, unsentBack, 2*w.later, found.Seen, found.Lost, found.Sites, found.GuessedSchema)
			t.Logf("problems: %q", found.Problems)
			if len(got) < all-c.most || found.Rows != len(got) || found.Seen < found.Rows || found.GuessedSchema != c.guessed || found.Stopped {
				t.Errorf("%d rows were lost, and the broken pages cost %d at most: %+v", all-len(got), c.most, found)
			}
			if found.Lost != 1 {
				t.Errorf("got %d lost records", found.Lost)
			}
			if err := s.View(func(tx replica.Tx) error {
				own, err := tx.Own(w.site)
				state, stateErr := tx.State()
				if err != nil || stateErr != nil || !own || state.HeldThrough != 0 || state.Site == w.site {
					t.Errorf("own %t, state %+v, errors %v %v", own, state, err, stateErr)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(before, contents(t, w.dir)) {
				t.Error("the salvage changed the damaged files")
			}
			// A second run finds the same and changes nothing.
			seq := counterOf(t, s)
			if again, err := Salvage(t.Context(), w.dir, s); err != nil || again.Rows != found.Rows || counterOf(t, s) != seq {
				t.Errorf("the second run gave %+v and the error %v", again, err)
			}
		})
	}
}

// contents reads every file of a directory.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all[e.Name()] = string(data)
	}
	return all
}

func counterOf(t *testing.T, s *Store) int64 {
	t.Helper()
	state, err := s.state()
	if err != nil {
		t.Fatal(err)
	}
	return state.Seq
}

func today() int64 { return time.Now().UnixMilli() / (24 * 60 * 60 * 1000) }

func remote(key string, at int64) replica.Row {
	return replica.Row{Key: replica.Key{Table: "t", Values: []replica.Value{str(key)}}, Version: replica.Version{
		Stamp: replica.Stamp{At: at, Site: 1000, N: 9}, From: 9, Columns: []replica.Column{{Name: "x", Value: str("theirs")}},
	}}
}
