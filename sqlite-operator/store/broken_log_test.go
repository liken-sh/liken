package store

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var brokenLogSeeds = flag.Int("brokenlog.seeds", 16, "how many power cuts during a checkpoint the test of a broken log makes")

// Without the rule for a broken log, four of the 16 files from the seed 6 give a
// row that nobody wrote.
var brokenLogFrom = flag.Uint64("brokenlog.from", firstBrokenLog, "the first seed of the power cuts with a broken log")

// versionsOf are the checksums of what a copy has now, with the key of each.
func versionsOf(t *testing.T, s *Store, all map[replica.Sum]string) {
	t.Helper()
	for _, c := range changes(t, s, 0) {
		if c.Version.Doubtful() {
			continue
		}
		all[c.Row.Sum()] = fmt.Sprintf("%s, at %d, n %d, dead %t", c.Key.Values[0].Bytes, c.Version.At, c.Version.N, c.Version.Dead)
	}
}

// The power fails while a checkpoint moves the log into the database, and the disk
// loses or changes a part of the log. The database then has pages of several
// commits, and SQLite reads the log only up to the damage. Every row that the
// salvage gives back is a version that a program wrote, with its own contents, or is
// doubtful.
func TestABrokenLogInventsNoRow(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for seed := *brokenLogFrom; seed < *brokenLogFrom+uint64(*brokenLogSeeds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			brokenLogInventsNoRow(t, rand.New(rand.NewPCG(seed, 5)))
		})
	}
}

func brokenLogInventsNoRow(t *testing.T, r *rand.Rand) {
	d := newDisk(t)
	s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, diskFiles{d})
	if err != nil {
		t.Fatal(err)
	}
	p, err := openProgram(diskFiles{d}.name())
	if err != nil {
		t.Fatal(err)
	}
	must(t, p, `PRAGMA synchronous = FULL; PRAGMA wal_autocheckpoint = 0`)
	written := map[replica.Sum]string{}
	write := func(commits int) {
		for range commits {
			key, size := r.IntN(60), r.IntN(700)
			if r.IntN(12) == 0 {
				size = 5000 + r.IntN(8000) // on pages of its own
			}
			sql := fmt.Sprintf(`INSERT INTO t VALUES ('key%d', hex(randomblob(%d))) ON CONFLICT(k) DO UPDATE SET a = excluded.a`, key, size)
			if r.IntN(5) == 0 {
				sql = fmt.Sprintf(`DELETE FROM t WHERE k = 'key%d'`, key)
			}
			must(t, p, sql)
			versionsOf(t, s, written)
			if r.IntN(15) == 0 {
				sealAll(t, s)
			}
		}
	}
	write(60)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	write(10 + r.IntN(40))
	before := len(d.log)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	cut := before + r.IntN(len(d.log)-before+1)
	if r.IntN(4) == 0 {
		write(1 + r.IntN(4)) // The log starts again from its beginning.
		cut = len(d.log)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files := d.cut(t, cut, r).files
	log := files[diskDatabase+"-wal"]
	// An empty log is a whole one: a checkpoint can leave it.
	at := 1 + int64(r.IntN(len(log)-1))
	if r.IntN(3) == 0 {
		at %= walHeader - frameHeader // Without the header, SQLite reads the database alone.
		at = max(at, 1)
	}
	switch r.IntN(3) {
	case 0:
		block := at - at%blockSize
		copy(log[block:], unreadableBlock)
	case 1:
		log[at] ^= 1 << r.IntN(8)
	default:
		log = log[:at]
	}
	aside, dir := t.TempDir(), t.TempDir()
	for name, data := range map[string][]byte{FileName: files[diskDatabase], FileName + "-wal": log} {
		if err := os.WriteFile(filepath.Join(aside, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	into := openStore(t, dir, small)
	if _, err := Salvage(t.Context(), aside, into); err != nil {
		t.Fatal(err)
	}
	got := map[replica.Sum]string{}
	versionsOf(t, into, got)
	var invented []string
	for sum, text := range got {
		if _, ok := written[sum]; !ok {
			invented = append(invented, text)
		}
	}
	if len(invented) > 0 {
		t.Errorf("nobody wrote these rows:\n%s", strings.Join(invented, "\n"))
	}
}

// asideWithoutLogFrom copies the files in dir from a disk that lost some blocks,
// after the first byte in which the log differs from an earlier one.
func asideWithoutLogFrom(t *testing.T, dir, earlier string, blocks int64) string {
	t.Helper()
	first, log := int64(0), contents(t, dir)[FileName+"-wal"]
	for first < int64(len(earlier)) && log[first] == earlier[first] {
		first++
	}
	var lost []int64
	for block := first/blockSize + 1; block*blockSize < int64(len(log)) && int64(len(lost)) < blocks; block++ {
		lost = append(lost, block)
	}
	return setAsideFrom(t, dir, map[string][]int64{FileName: nil, FileName + "-wal": lost})
}

// SQLite reads the log up to a block that is gone. What is after it, or what a
// checkpoint moved into the database, comes back too.
func TestSalvageOfABrokenLog(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name       string
		checkpoint bool
		blocks     int64
		want       string
	}{
		{"the rest of the log is gone", false, math.MaxInt64, "before=old,database=x"},
		{"one block of the log is gone", false, 1, "after=x,before=new,database=x,in=x"},
		{"the database has the later rows too", true, math.MaxInt64, "after=x,before=new,database=x,in=x"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, new := t.TempDir(), t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			write := func(sql string) {
				t.Helper()
				must(t, p, sql)
				sealAll(t, s)
			}
			write(`INSERT INTO t VALUES ('database', 'x')`)
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			write(`INSERT INTO t VALUES ('before', 'old')`)
			log := contents(t, dir)[FileName+"-wal"]
			write(`INSERT INTO t VALUES ('in', 'x')`)
			write(`INSERT INTO t VALUES ('after', 'x')`)
			write(`UPDATE t SET a = 'new' WHERE k = 'before'`)
			record := lostEdit(1)
			if err := s.Update(func(tx replica.Tx) error { return tx.AddLost(record) }); err != nil {
				t.Fatal(err)
			}
			if c.checkpoint {
				if _, err := s.Checkpoint(0); err != nil {
					t.Fatal(err)
				}
			}
			into := openStore(t, new, small)
			found, err := Salvage(t.Context(), asideWithoutLogFrom(t, dir, log, c.blocks), into)
			if err != nil {
				t.Fatal(err)
			}
			if found.Lost == 1 != (c.blocks == 1 || c.checkpoint) {
				t.Errorf("%d lost records came back", found.Lost)
			}
			p = program(t, new)
			if got := textOf(t, p, `SELECT group_concat(k || '=' || a) FROM (SELECT * FROM t ORDER BY k)`); got != c.want {
				t.Errorf("the rows %q came back, want %q: %+v", got, c.want, found)
			}
			if n := strings.Count(c.want, "="); found.Rows != n {
				t.Errorf("%d rows were counted, want %d", found.Rows, n)
			}
		})
	}
}

// An edit without a checksum comes back as doubtful from a file with a broken log. When it is
// only behind the damage, nothing proves that somebody saw it, so it only counts.
// A whole version stays in the table, also when it is older, and also when the edit
// deleted it. The contents of the edit are then in liken_lost.
func TestSalvageCountsWhatABrokenLogLeavesOut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, later             string
		sealed                  bool
		rows, doubtful, leftOut int
		want                    string
	}{
		{"only earlier versions came back", `INSERT INTO t VALUES ('later', 'x')`, false, 3, 2, 2, "changed=old deleted=old new=y? same=old"},
		{"every row has a checksum", `INSERT INTO t VALUES ('later', 'x')`, true, 5, 0, 0, "changed=y later=x new=y same=old"},
		{"a checkpoint moved later versions of two", `UPDATE t SET a = 'z' WHERE k IN ('changed', 'new')`, true, 4, 2, 0, "changed=z new=z same=old"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, small)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('changed', 'old'), ('deleted', 'old'), ('same', 'old')`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			must(t, p, `UPDATE t SET a = 'y' WHERE k = 'changed'; INSERT INTO t VALUES ('new', 'y'); DELETE FROM t WHERE k = 'deleted'`)
			log := contents(t, dir)[FileName+"-wal"]
			must(t, p, c.later)
			if c.sealed {
				sealAll(t, s)
				if _, err := s.Checkpoint(0); err != nil {
					t.Fatal(err)
				}
			}
			// The first frame after the three edits is bad, and nothing before it.
			aside := t.TempDir()
			for name, data := range contents(t, dir) {
				if name == FileName+"-wal" {
					data = data[:len(log)+100] + "?" + data[len(log)+101:]
				}
				if err := os.WriteFile(filepath.Join(aside, name), []byte(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			new := t.TempDir()
			found, err := Salvage(t.Context(), aside, openStore(t, new, small))
			if found.ContentsKnown {
				t.Errorf("Salvage knows the contents %+v without a part of the log", found.Contents)
			}
			if err != nil || found.LeftOut != c.leftOut || found.Doubtful != c.doubtful || found.Rows != c.rows {
				t.Errorf("got %+v and the error %v, want %d rows, %d doubtful, and %d left out", found, err, c.rows, c.doubtful, c.leftOut)
			}
			// Examine has no copy to compare with, so it counts more.
			a, seen, err := Examine(t.Context(), aside)
			if err = errors.Join(err, a.Close()); err != nil || seen.LeftOut < c.leftOut || seen.Doubtful < c.doubtful || seen.Doubtful > 5 || seen.ContentsKnown {
				t.Errorf("Examine gave %+v and the error %v", seen, err)
			}
			got := textOf(t, program(t, new), `SELECT group_concat(k || '=' || a || iif(liken_at < 0, '?', ''), ' ') FROM (SELECT * FROM t JOIN liken_sync_t USING (k) ORDER BY k)`)
			if n := int(count(t, program(t, new), `SELECT count(*) FROM liken_lost WHERE json_extract(contents, '$.a') = 'y'`)) + strings.Count(c.want, "?"); n != c.doubtful {
				t.Errorf("%d of %d doubtful edits are in the table or in liken_lost", n, c.doubtful)
			}
			if got != c.want {
				t.Errorf("the rows %q came back, want %q", got, c.want)
			}
		})
	}
}

// The deletion of a row is in the lost part of the log, so the salvage finds the
// row again, with its old version. The other copies have the deletion, which wins.
func TestADeletionInTheLostPartOfTheLogStays(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, by := range []string{"a", "b"} {
		t.Run("deleted on "+by, func(t *testing.T) {
			p := newPair(t, "a", "b", "c")
			a := p.n["a"]
			p.exec("a", `INSERT INTO t VALUES ('one', 'x'), ('two', 'x')`)
			p.round()
			if _, err := a.store.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
			p.exec("a", `UPDATE t SET a = 'y' WHERE k = 'two'`)
			log := contents(t, a.dir)[FileName+"-wal"]
			p.exec(by, `DELETE FROM t WHERE k = 'one'`)
			p.deliver()
			p.round()
			if got := p.rows("a"); got != "two=y " {
				t.Fatalf("before the damage, a has the rows %q", got)
			}
			aside := asideWithoutLogFrom(t, a.dir, log, math.MaxInt64)
			p.stop("a")
			p.must(Refill(t.Context(), a.dir, "boot", openStore(t, t.TempDir(), pairSchema), nil))
			s, err := Open(t.Context(), Options{Dir: a.dir, BootID: "boot"})
			p.must(err)
			_, err = Salvage(t.Context(), aside, s)
			p.must(errors.Join(err, s.Close()))
			p.must(p.open("a", "boot"))
			if got := p.rows("a"); !strings.Contains(got, "one=x") {
				t.Fatalf("the salvage gave back the rows %q, so this tests nothing", got)
			}
			p.link()
			p.round()
			p.round()
			if problem := p.settled(); problem != "" {
				t.Error(problem)
			}
			for _, name := range p.names {
				if got := p.rows(name); got != "two=y " {
					t.Errorf("%s has the rows %q", name, got)
				}
			}
		})
	}
}

func TestWhereTheLogEnds(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	p := program(t, dir)
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, hex(randomblob(200)) FROM n`)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	// The next commits start the log again, and leave most of the earlier one.
	earlier := contents(t, dir)[FileName+"-wal"]
	for i := range 6 {
		must(t, p, fmt.Sprintf(`UPDATE t SET a = 'x' WHERE k = '%d'`, i+1))
	}
	log := contents(t, dir)[FileName+"-wal"]
	const header, stride = walHeader - frameHeader, frameHeader + testPage
	present := 0
	for log[header+present*stride+8:][:8] == log[16:24] {
		present++
	}
	if len(log) != len(earlier) || present < 6 || header+(present+5)*stride > len(log) {
		t.Fatalf("the log has %d bytes after %d, and %d present frames", len(log), len(earlier), present)
	}
	flip := func(places ...int) string {
		changed := []byte(log)
		for _, at := range places {
			changed[at] ^= 4
		}
		return string(changed)
	}
	lose := func(at int) string {
		changed := []byte(log)
		copy(changed[at-at%blockSize:], unreadableBlock)
		return string(changed)
	}
	for _, c := range []struct {
		name, log string
		unread    bool
		later     bool // whether the whole frames after the damage count
	}{
		{"nothing is wrong", log, false, true},
		{"the log is empty", "", false, false},
		{"it is as short as its header", log[:header], false, false},
		{"it ends in the header", log[:10], true, false},
		{"a bit in the header", flip(20), true, true},
		{"a bit in the first frame", flip(header + 500), true, true},
		{"a bit in the third frame", flip(header + 2*stride + 500), true, true},
		{"a bit in the checksum of the third frame", flip(header + 2*stride + 17), true, true},
		{"a bit in the salt of the third frame", flip(header + 2*stride + 9), true, true},
		{"a bit in the second frame, and in the last", flip(header+stride+500, header+(present-1)*stride+500), true, true},
		{"a bit in the last frame", flip(header + (present-1)*stride + 500), true, true},
		{"a bit in the earlier log", flip(header + (present+2)*stride + 500), false, true},
		{"a block of the present log", lose(header + 2*stride + 500), true, true},
		{"a block of the earlier log", lose(header + (present+3)*stride), true, true},
		{"the end is in a frame", log[:header+2*stride+500], true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName+"-wal"), []byte(c.log), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := readLogFile(filepath.Join(dir, FileName+"-wal"), testPage, -1, &unread{})
			if got.unread != c.unread || len(got.later) > 0 != c.later || err != nil {
				t.Errorf("got %+v and the error %v", got, err)
			}
			for page, place := range got.later {
				if frame := place - frameHeader; c.log[frame:frame+stride] != log[frame:frame+stride] {
					t.Errorf("the damaged frame of the page %d counts", page)
				}
			}
			if !c.unread && !maps.Equal(got.pages, got.later) {
				t.Errorf("SQLite reads the pages %v of the whole log %v", got.pages, got.later)
			}
		})
	}
	if got, err := readLog(t.TempDir(), &unread{}); got.unread || len(got.later) > 0 || err != nil {
		t.Errorf("without a log, got %+v and the error %v", got, err)
	}
}
