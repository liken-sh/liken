package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// edits are what each key had, with a number that grows with each edit.
type edits map[string]int

// see notes the latest number that a query gives for each key.
func (e edits) see(t *testing.T, dir, sql string) {
	t.Helper()
	c, err := openProgram(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	stmt, _, err := c.Prepare(sql)
	// SQLite can stop at a page of another commit, and nobody can read on.
	if errors.Is(err, sqlite3.CORRUPT) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for stmt.Step() {
		e[stmt.ColumnText(0)] = max(e[stmt.ColumnText(0)], stmt.ColumnInt(1))
	}
	if err := stmt.Err(); err != nil && !errors.Is(err, sqlite3.CORRUPT) {
		t.Fatal(err)
	}
}

// seeEdits leaves out a row with no version, and one that SQLite finds in a scan and
// not by its number, because the page above it is of another commit. Salvage counts
// such rows and does not take them.
const seeEdits = `SELECT t.k, CAST(substr(a, 1, 8) AS INTEGER) FROM t NOT INDEXED CROSS JOIN liken_sync_t AS s NOT INDEXED WHERE t.k = s.k
	AND (SELECT count(*) FROM t AS x NOT INDEXED WHERE x.rowid = t.rowid) = 1 AND (SELECT count(*) FROM liken_sync_t AS x NOT INDEXED WHERE x.rowid = s.rowid) = 1`

func writeFiles(t *testing.T, files map[string]string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A block of the log is bad. Everything that SQLite could still read in the files,
// with the log or without it, is afterwards in the table or in liken_lost, or a later
// edit is. The last edits are after the damage, and most of them come back too. No row
// has contents that nobody wrote.
func TestABadBlockInTheLogLeavesNoEditOut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, place := range []struct {
		name string
		at   float64
	}{{"start", 0}, {"middle", 0.5}, {"end", 1}} {
		for _, sealed := range []bool{false, true} {
			for _, half := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, sealed %t, half a checkpoint %t", place.name, sealed, half), func(t *testing.T) {
					badBlockInTheLog(t, place.at, sealed, half)
				})
			}
		}
	}
}

func badBlockInTheLog(t *testing.T, place float64, sealed, half bool) {
	// With the seed 5, an index hides the last edit of a row.
	r := rand.New(rand.NewPCG(uint64(place*10)+*brokenLogFrom-1, 7))
	dir, n, written, last := t.TempDir(), 0, map[string]bool{}, edits{}
	s := openStore(t, dir, small)
	p := program(t, dir)
	write := func(commits int) {
		for range commits {
			n++
			key, value := fmt.Sprintf("key%d", r.IntN(60)), fmt.Sprintf("%08d%0*d", n, 300+r.IntN(300), 0)
			written[key+value], last[key] = true, n
			must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('%s', '%s') ON CONFLICT(k) DO UPDATE SET a = excluded.a`, key, value))
		}
		if sealed {
			sealAll(t, s)
		}
	}
	write(80)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
	write(20)
	write(20)
	files := contents(t, dir)
	delete(files, FileName+"-shm")
	if half {
		before, log := files[FileName], files[FileName+"-wal"]
		if _, err := s.Checkpoint(0); err != nil {
			t.Fatal(err)
		}
		mixed := []byte(contents(t, dir)[FileName])
		for at := 0; at+blockSize <= len(before); at += blockSize {
			if r.IntN(2) == 0 {
				copy(mixed[at:at+blockSize], before[at:])
			}
		}
		files = map[string]string{FileName: string(mixed), FileName + "-wal": log}
	}
	log := []byte(files[FileName+"-wal"])
	block := int(place*float64(len(log)-1)) / blockSize * blockSize
	clear(log[block:min(block+blockSize, len(log))])
	files[FileName+"-wal"] = string(log)

	readable := edits{}
	readable.see(t, writeFiles(t, files), seeEdits)
	readable.see(t, writeFiles(t, map[string]string{FileName: files[FileName]}), seeEdits)
	new := t.TempDir()
	into := openStore(t, new, small)
	found, err := Salvage(t.Context(), writeFiles(t, files), into)
	if err != nil || len(found.Problems) == 0 || found.ContentsKnown {
		t.Fatalf("got %+v and the error %v", found, err)
	}
	// SQLite often reads little of a file with half a checkpoint.
	if n := found.Rows + found.Doubtful; n < 20 || !half && len(readable) < 20 {
		t.Fatalf("SQLite can read %d keys, and %d rows came back, so this tests little", len(readable), n)
	}
	back := edits{}
	back.see(t, new, seeEdits)
	back.see(t, new, `SELECT json_extract(key, '$[0]'), CAST(substr(json_extract(contents, '$.a'), 1, 8) AS INTEGER) FROM liken_lost`)
	if found.Seen < len(readable) {
		t.Errorf("Salvage counts %d keys, and SQLite could read %d", found.Seen, len(readable))
	}
	for key, n := range readable {
		if back[key] < n {
			t.Errorf("%s has the edit %d after the salvage, and SQLite could read %d", key, back[key], n)
		}
	}
	behind, came := 0, 0 // the edits of the last twenty
	for key, n := range last {
		if n > 100 {
			behind++
		}
		if n > 100 && back[key] == n {
			came++
		}
	}
	if came+found.LeftOut < behind/2 {
		t.Errorf("%d of the last %d edits came back, and %d were counted", came, behind, found.LeftOut)
	}
	for _, c := range changes(t, into, 0) {
		value := ""
		for _, column := range c.Version.Columns {
			value += string(column.Value.Bytes)
		}
		if key := string(c.Key.Values[0].Bytes); !written[key+value] {
			t.Errorf("nobody wrote %.20q into %s", value, key)
		}
		if !c.Version.Doubtful() && !sealed {
			t.Errorf("a row that nothing proves came back as whole: %+v", c.Version.Stamp)
		}
	}
	records := edits{}
	count := `SELECT 'records', count(*) FROM liken_lost`
	records.see(t, new, count)
	first := records["records"]
	if _, err := Salvage(t.Context(), writeFiles(t, files), into); err != nil {
		t.Fatal(err)
	}
	if records.see(t, new, count); records["records"] != first {
		t.Errorf("there were %d lost records, and a second salvage made %d of them", first, records["records"])
	}
}

// Large rows go past the memory that a salvage takes, and the state of the file can
// be gone too.
func TestTheLimitsOfDoubtfulRows(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const size = 1<<20 - 100
	for _, c := range []struct {
		name, damage string
		rows         int
	}{{"a whole state", ``, 36}, {"no state", `DELETE FROM liken_state;`, 2}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			opened(t, dir)
			p := program(t, dir)
			must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT i, zeroblob(%d) FROM n;
				%s PRAGMA wal_checkpoint(TRUNCATE); CREATE TABLE more(a)`, c.rows, size, c.damage))
			breakLog(t, dir, frameAt(0)+100)
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			new := t.TempDir()
			found, err := Salvage(t.Context(), writeFiles(t, files), openStore(t, new, small))
			if err != nil {
				t.Fatal(err)
			}
			n := int(count(t, program(t, new), `SELECT count(*) FROM t JOIN liken_sync_t USING (k) WHERE liken_at < 0`))
			if n == 0 || n*size > unprovenBytes || found.Doubtful != n || found.LeftOut != c.rows-n {
				t.Errorf("%d rows are doubtful: %+v", n, found)
			}
		})
	}
}

// Open found a wrong counter and gave each unsealed row a new number, so the number of an
// edit is no longer the one of its row. A salvage before the next seal still brings the
// edits back, and counts the deletion.
func TestSalvageAfterARepairOfTheCounter(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	must(t, program(t, dir), `INSERT INTO t VALUES ('gone', 'x'), ('one', 'x'), ('two', 'x'); DELETE FROM t WHERE k = 'gone'; UPDATE liken_state SET seq = 1`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	opened(t, dir) // It does the repair.
	into := t.TempDir()
	found, err := Salvage(t.Context(), dir, openStore(t, into, small))
	if n := count(t, program(t, into), `SELECT count(*) FROM t WHERE a = 'x'`); err != nil || n != 2 || found.Doubtful != 2 || found.LeftOut != 1 {
		t.Errorf("%d of 2 rows are back, with the error %v: %+v", n, err, found)
	}
}
