package store

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A gap in the log can hide where a row is now. Each case has a page after the gap that
// still looks right for the key, with contents that are not those of the last edit.
const alikeWithIndex = `
	CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT);
	CREATE TABLE u (k TEXT NOT NULL PRIMARY KEY, a TEXT);
	CREATE TABLE w (k TEXT NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID;
	CREATE INDEX by_a ON w (a)`

func framesIn(log string) int64 { return (int64(len(log)) - frameAt(0)) / frameSize }

// endsAt is the number of the frame that ends each commit.
func endsAt(log string) (ends []int64) {
	for n := range framesIn(log) {
		if binary.BigEndian.Uint32([]byte(log[frameAt(n)+4:])) != 0 {
			ends = append(ends, n)
		}
	}
	return ends
}

func rowOf(t *testing.T, s *Store, table, key string) (row replica.Row) {
	t.Helper()
	if err := s.View(func(tx replica.Tx) error {
		c, _, err := tx.Row(replica.Key{Table: table, Values: []replica.Value{str(key)}})
		row = c.Row
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestAPageThatLooksRightAfterAGap(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	sixty := func(table string) string {
		return `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 59) INSERT INTO ` + table + ` SELECT printf('key%02d', i), 'old ' || hex(zeroblob(100)) FROM n;`
	}
	for _, c := range []struct {
		name       string
		sealed     string
		later      []string // The first frames of the log to the last are damaged in turn.
		table, key string
	}{
		{"a page that is free since the same commit", sixty("t"), []string{
			`UPDATE t SET a = 'middle' WHERE k = 'key58'`,
			`BEGIN; DELETE FROM t WHERE k < 'key55'; UPDATE t SET a = 'new' WHERE k = 'key58'; COMMIT`,
			`INSERT INTO u VALUES ('zz', 'x')`,
		}, "t", "key58"},
		{"a page of an index", `INSERT INTO w VALUES ('filler 1', 'z1'), ('filler 2', 'z2'), ('anna', 'anna'), ('robert', 'bob'), ('bob', 'none')`, []string{
			`INSERT INTO w VALUES ('first', 'x')`,
			`UPDATE w SET a = 'builder' WHERE k = 'bob'`,
		}, "w", "bob"},
		// The edit writes over the rest of the former value, and only that frame is damaged.
		{"the rest of a large value", `INSERT INTO t VALUES ('large', hex(zeroblob(3000))), ('small', 'x')`, []string{
			`UPDATE t SET a = '1' || a WHERE k = 'large'`,
			`UPDATE t SET a = replace(a, '0', '7') WHERE k = 'large'`,
			`UPDATE t SET a = 'y' WHERE k = 'small'`,
		}, "t", "large"},
		// Both tables have the same rows, so the checksums of one also fit the other.
		{"another table with the same contents", sixty("t") + sixty("u"), []string{
			`UPDATE t SET a = 'middle' WHERE k = 'key58'; UPDATE u SET a = 'middle' WHERE k = 'key58'`,
			`UPDATE t SET a = 'new' WHERE k = 'key58'`,
			`UPDATE u SET a = 'other' WHERE k = 'key57'`,
			`INSERT INTO w VALUES ('zz', 'x')`,
		}, "t", "key58"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := restartedWith(t, dir, testBoot, alikeWithIndex)
			p := program(t, dir)
			must(t, p, c.sealed)
			sealEverything(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			for _, sql := range c.later {
				must(t, p, sql)
			}
			real, files := rowOf(t, s, c.table, c.key), contents(t, dir)
			delete(files, FileName+"-shm")
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			for damaged := range framesIn(files[FileName+"-wal"]) {
				aside := writeFiles(t, files)
				breakLog(t, aside, frameAt(damaged)+100)
				into := openStore(t, t.TempDir(), alikeWithIndex)
				if _, err := Salvage(t.Context(), aside, into); err != nil {
					t.Fatal(err)
				}
				if got := rowOf(t, into, c.table, c.key); got.Version.N == real.Version.N && !got.Version.Doubtful() && got.Sum() != real.Sum() {
					t.Errorf("with damage in frame %d, the edit %d is whole with the contents %.40q", damaged, got.Version.N, got.Version.Columns[0].Value.Bytes)
				}
			}
		})
	}
}

// A checksum has the contents of a row in it, and not the page. So a page of another table
// with the same rows can stand in for one that is gone, and then it gives the same values.
// Whatever is damaged, a row with a checksum is one that somebody wrote into this table.
func TestTwoTablesWithTheSameContents(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := restartedWith(t, dir, testBoot, alikeWithIndex)
	p := program(t, dir)
	written := map[replica.Sum]string{}
	step := func(sql string) {
		must(t, p, sql)
		versionsOf(t, s, written)
		sealEverything(t, s)
	}
	for _, table := range []string{"t", "u", "w"} {
		step(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 59) INSERT INTO ` + table + ` SELECT printf('key%02d', i), 'old ' || hex(zeroblob(100)) FROM n`)
	}
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for _, sql := range []string{`UPDATE t SET a = 'one' WHERE k = 'key58'`, `UPDATE u SET a = 'one' WHERE k = 'key58'`, `UPDATE w SET a = 'one' WHERE k = 'key58'`,
		`UPDATE t SET a = 'two' WHERE k = 'key58'`, `UPDATE u SET a = 'other' WHERE k = 'key57'`, `UPDATE w SET a = 'two' WHERE k = 'key58'`} {
		step(sql)
	}
	files := contents(t, dir)
	delete(files, FileName+"-shm")
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	check := func(what string, aside string) {
		into := openStore(t, t.TempDir(), alikeWithIndex)
		found, err := Salvage(t.Context(), aside, into)
		if err != nil {
			t.Fatal(err)
		}
		got := map[replica.Sum]string{}
		versionsOf(t, into, got)
		for sum, text := range got {
			if written[sum] == "" {
				t.Errorf("%s: nobody wrote %s", what, text)
			}
		}
		if len(got) < 100 {
			t.Errorf("%s: only %d rows came back: %+v", what, len(got), found)
		}
	}
	for frame := range framesIn(files[FileName+"-wal"]) {
		aside := writeFiles(t, files)
		breakLog(t, aside, frameAt(frame)+100)
		check(fmt.Sprint("frame ", frame), aside)
	}
	for page := 1; page < len(files[FileName])/pageSize; page++ {
		data := []byte(files[FileName])
		copy(data[page*pageSize:], make([]byte, 60))
		check(fmt.Sprint("page ", page+1), writeFiles(t, map[string]string{FileName: string(data), FileName + "-wal": files[FileName+"-wal"]}))
	}
}

// besideNewer gives the files of a copy whose log has commits that SQLite never showed. Their
// process was killed during the commit, or the power failed. The next commit went over their
// first frames, and the others are behind it, with the same salts.
func besideNewer(t *testing.T, lost func(*sqlite3.Conn)) (files map[string]string, before int) {
	t.Helper()
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('row', 'first')`)
	sealEverything(t, s)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('other', 'x')`)
	base := contents(t, dir)
	delete(base, FileName+"-shm")
	other := writeFiles(t, base)
	never := program(t, other)
	lost(never)
	behind := contents(t, other)[FileName+"-wal"]
	must(t, p, `UPDATE t SET a = 'acknowledged' WHERE k = 'row'`)
	files = contents(t, dir)
	delete(files, FileName+"-shm")
	before = len(files[FileName+"-wal"])
	files[FileName+"-wal"] += behind[before:]
	if err := errors.Join(p.Close(), never.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	return files, before
}

// The process of a large import was killed during its commit.
func TestAKilledCommitIsNoWholeOne(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	files, _ := besideNewer(t, func(c *sqlite3.Conn) {
		must(t, c, `BEGIN; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT 'import ' || i, hex(randomblob(1500)) FROM n;
			UPDATE t SET a = 'never committed' WHERE k = 'row'; COMMIT`)
	})
	s := restarted(t, writeFiles(t, files), "boot-2")
	if got := rowOf(t, s, "t", "row"); string(got.Version.Columns[0].Value.Bytes) != "acknowledged" {
		t.Errorf("Open put %+v in the place of an edit that a program had finished", got)
	}
	into := openStore(t, t.TempDir(), small)
	if _, err := Salvage(t.Context(), writeFiles(t, files), into); err != nil {
		t.Fatal(err)
	}
	noneOfTheLost(t, into)
}

func noneOfTheLost(t *testing.T, s *Store) {
	t.Helper()
	for _, c := range changes(t, s, 0) {
		if !c.Version.Doubtful() && !c.Version.Dead && strings.HasPrefix(string(c.Version.Columns[0].Value.Bytes), "never") {
			t.Errorf("%s came back as whole, and SQLite never showed it: %+v", c.Key.Values[0].Bytes, c.Version.Stamp)
		}
	}
}

// Several commits are behind the newer one. The damage can also hide where that one ends.
func TestSeveralCommitsThatSQLiteNeverShowed(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	files, before := besideNewer(t, func(c *sqlite3.Conn) {
		for i := range 6 {
			must(t, c, fmt.Sprintf(`UPDATE t SET a = 'never synced %d' WHERE k = 'row'`, i))
		}
	})
	if n := len(endsAt(files[FileName+"-wal"])); n < 6 {
		t.Fatalf("the log has %d commits, so this tests nothing", n)
	}
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprintf("a hidden end %t", hidden), func(t *testing.T) {
			aside := writeFiles(t, files)
			if hidden {
				breakLog(t, aside, int64(before)-100)
			}
			into := openStore(t, t.TempDir(), small)
			if _, err := Salvage(t.Context(), aside, into); err != nil {
				t.Fatal(err)
			}
			noneOfTheLost(t, into)
		})
	}
}

// Nothing is damaged. The rows of a commit that no program saw do not appear, and Open says
// once how many there are.
func TestNothingOfAKilledCommitComesBack(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, rows := range []int{3, 30, 300} {
		t.Run(fmt.Sprint(rows), func(t *testing.T) {
			files, _ := besideNewer(t, func(c *sqlite3.Conn) {
				must(t, c, fmt.Sprintf(`BEGIN; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT 'never ' || i, hex(randomblob(1500)) FROM n;
					UPDATE t SET a = 'never committed' WHERE k = 'row'; COMMIT`, rows))
			})
			dir := writeFiles(t, files)
			s := restarted(t, dir, "boot-2")
			p := program(t, dir)
			if n, lost := count(t, p, `SELECT count(*) FROM t`), count(t, p, `SELECT count(*) FROM liken_lost`); n != 2 || lost != 0 {
				t.Errorf("the table has %d rows, want 2, and liken_lost has %d", n, lost)
			}
			if got := s.Regained(); got == nil || !got.PowerCut || got.NotShown == 0 || got.LeftOut != got.NotShown || got.Rows+got.Doubtful+len(got.Kept) != 0 {
				t.Errorf("Open says %+v", got)
			}
			wantSettled(t, s, dir)
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			if again := restarted(t, dir, "boot-3").Regained(); again != nil {
				t.Errorf("the next start says %+v again", again)
			}
			into := openStore(t, t.TempDir(), small)
			found, err := Salvage(t.Context(), writeFiles(t, files), into)
			if n := len(changes(t, into, 0)); err != nil || n != 2 {
				t.Errorf("Salvage gave %d rows, want 2: %+v, %v", n, found, err)
			}
		})
	}
}

var killedSeeds = flag.Int("killed.seeds", 12, "how many killed commits the test of the rows that no program saw makes")

// A process is killed during a commit of any size, and others go on. No row of that commit
// is in a table after the next start.
func TestNoRowOfAKilledCommitAppears(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = small + `; CREATE TABLE w (k TEXT NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`
	reports, appeared := 0, 0
	for seed := range *killedSeeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(uint64(seed), 17))
			dir := t.TempDir()
			s := restartedWith(t, dir, testBoot, schema)
			p := program(t, dir)
			edit := func(c *sqlite3.Conn, who string, rows int) {
				must(t, c, `BEGIN IMMEDIATE`)
				for range rows {
					must(t, c, fmt.Sprintf(`INSERT INTO %s VALUES ('key%d', '%s ' || hex(randomblob(%d))) ON CONFLICT (k) DO UPDATE SET a = excluded.a`,
						[]string{"t", "w"}[r.IntN(2)], r.IntN(2000), who, r.IntN(300)))
				}
				must(t, c, `COMMIT`)
			}
			edit(p, "seen", 1+r.IntN(500))
			if r.IntN(2) == 0 {
				sealEverything(t, s)
			}
			if r.IntN(2) == 0 {
				must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			}
			for range 1 + r.IntN(4) {
				edit(p, "seen", 1+r.IntN(3))
			}
			base := contents(t, dir)
			delete(base, FileName+"-shm")
			other := writeFiles(t, base)
			killed := program(t, other)
			edit(killed, "never", int(math.Pow(300, r.Float64())))
			behind := contents(t, other)[FileName+"-wal"]
			for range 1 + r.IntN(3) {
				edit(p, "seen", 1+r.IntN(3))
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			if n := len(files[FileName+"-wal"]); n < len(behind) {
				files[FileName+"-wal"] += behind[n:]
			}
			if err := errors.Join(p.Close(), killed.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			dir = writeFiles(t, files)
			s = restartedWith(t, dir, "boot-2", schema)
			if s.Regained() != nil {
				reports++
			}
			p = program(t, dir)
			if n := count(t, p, `SELECT (SELECT count(*) FROM t WHERE a LIKE 'never%') + (SELECT count(*) FROM w WHERE a LIKE 'never%')`); n > 0 {
				appeared++
				t.Logf("%d rows appeared: %+v", n, s.Regained())
			}
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Logf("%d killed commits: %d reports, and rows appeared after %d", *killedSeeds, reports, appeared)
	if appeared > 0 {
		t.Error("a row that no program saw is in a table")
	}
}

// After a power cut, several commits are behind a gap. SQLite, and not Open, is the first to
// use the file, and its next commit goes over the gap. Then a program is killed when two
// frames of one more commit are in the log, so nothing shows where the earlier ones begin.
// The acknowledged edit stays, and Open says that there was something else.
func TestAnAcknowledgedEditStays(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprintf("a killed commit %t", hidden), func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('row', 'first')`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('other', 'x')`)
			base := contents(t, dir)
			delete(base, FileName+"-shm")
			other := writeFiles(t, base)
			lost := program(t, other)
			for i := range 8 {
				must(t, lost, fmt.Sprintf(`UPDATE t SET a = 'never seen %d' WHERE k = 'row'`, i))
			}
			behind := contents(t, other)[FileName+"-wal"]
			must(t, p, `UPDATE t SET a = 'acknowledged' WHERE k = 'row'`)
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			log := files[FileName+"-wal"]
			if hidden {
				must(t, p, `INSERT INTO t VALUES ('killed', 'x')`)
				log = contents(t, dir)[FileName+"-wal"][:len(log)+2*frameSize]
			}
			files[FileName+"-wal"] = log + behind[len(log):]
			if err := errors.Join(p.Close(), lost.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			into := openStore(t, t.TempDir(), small)
			found, err := Salvage(t.Context(), writeFiles(t, files), into)
			if err != nil {
				t.Fatal(err)
			}
			opened := restarted(t, writeFiles(t, files), "boot-2")
			if got := rowOf(t, opened, "t", "row"); string(got.Version.Columns[0].Value.Bytes) != "acknowledged" {
				t.Errorf("Open gave %q, %+v", got.Version.Columns[0].Value.Bytes, got.Version.Stamp)
			}
			// The edit has no checksum yet, and an earlier one has. So Salvage counts it as
			// doubtful, and keeps its contents.
			if n, err := into.lostCount(); err != nil || n == 0 || found.Doubtful == 0 {
				t.Errorf("Salvage gave %+v and %d lost records, %v", found, n, err)
			}
			noneOfTheLost(t, into)
			if got := opened.Regained(); got == nil {
				t.Error("Open says nothing")
			} else {
				t.Logf("Open says %+v", got)
			}
		})
	}
}
