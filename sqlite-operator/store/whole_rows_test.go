package store

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var wholeSeeds = flag.Int("whole.seeds", 6, "how many damaged logs the test of rows without a checksum makes")

var wholeFrom = flag.Uint64("whole.from", 1, "the first seed of the test of rows without a checksum")

// Two pairs of tables have the same form and the same keys, so a page of one looks like a
// page of the other. Rows come and go, and pages move from table to table.
const alike = `
	CREATE TABLE a (k TEXT NOT NULL PRIMARY KEY, v TEXT);
	CREATE TABLE b (k TEXT NOT NULL PRIMARY KEY, v TEXT);
	CREATE TABLE c (k TEXT NOT NULL PRIMARY KEY, v TEXT) WITHOUT ROWID;
	CREATE TABLE d (k TEXT NOT NULL PRIMARY KEY, v TEXT) WITHOUT ROWID;
	CREATE TABLE e (k TEXT NOT NULL PRIMARY KEY, v TEXT) WITHOUT ROWID;
	CREATE INDEX by_v ON e (v)`

// changedPart is from the first byte that differs to the last. The log starts again from
// its beginning after a checkpoint of all of it.
func changedPart(before, after string) (from, to int) {
	for from < len(before) && before[from] == after[from] {
		from++
	}
	to = len(after)
	for to == len(before) && to > from && before[to-1] == after[to-1] {
		to, before = to-1, before[:to-1]
	}
	return from, to
}

// Some frames of the log are damaged, and whole commits come later. No row without a checksum
// comes back as a whole one then, because it can be an older edit, or the contents of another
// table. See plans/open-problems/rows-without-a-checksum-after-a-gap.md.
func TestNoWholeRowWithoutAChecksumAfterAGap(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	proven, doubtful := 0, 0
	for seed := *wholeFrom; seed < *wholeFrom+uint64(*wholeSeeds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			more, others := wholeRowsAreLast(t, rand.New(rand.NewPCG(seed, 11)))
			proven, doubtful = proven+more, doubtful+others
		})
	}
	t.Logf("%d rows were whole without a checksum, and %d are doubtful", proven, doubtful)
}

func wholeRowsAreLast(t *testing.T, r *rand.Rand) (proven, doubtful int) {
	dir := t.TempDir()
	s := openStore(t, dir, alike)
	p := program(t, dir)
	must(t, p, `PRAGMA wal_autocheckpoint = 0`)
	write := func(commits int) {
		for range commits {
			must(t, p, `BEGIN IMMEDIATE`)
			for range 1 + r.IntN(4) {
				table, first, size := string("abcd"[r.IntN(4)]), r.IntN(120), r.IntN(500)
				if r.IntN(10) == 0 {
					size = 3000 + r.IntN(9000)
				}
				switch r.IntN(9) {
				case 5, 6: // The row that stays gets an edit after its page is free.
					must(t, p, fmt.Sprintf(`DELETE FROM %[1]s WHERE CAST(k AS INTEGER) BETWEEN %[2]d AND %[3]d; INSERT INTO %[1]s VALUES (%[4]d, hex(randomblob(40))) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, table, first, first+20+r.IntN(80), max(0, first-1-r.IntN(3))))
				case 7, 8:
					must(t, p, fmt.Sprintf(`INSERT INTO e VALUES (%d, %d) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, r.IntN(30), r.IntN(30)))
				case 0: // Whole pages are free then.
					must(t, p, fmt.Sprintf(`DELETE FROM %s WHERE CAST(k AS INTEGER) BETWEEN %d AND %d`, table, first, first+r.IntN(60)))
				case 1:
					must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT %d UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO %s SELECT i, hex(randomblob(%d)) FROM n WHERE true ON CONFLICT (k) DO UPDATE SET v = excluded.v`, first, first+r.IntN(40), table, size/8))
				default:
					must(t, p, fmt.Sprintf(`INSERT INTO %s VALUES (%d, hex(randomblob(%d))) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, table, first, size))
				}
			}
			must(t, p, `COMMIT`)
		}
	}
	write(30)
	sealEverything(t, s)
	if r.IntN(3) > 0 {
		if _, err := s.Checkpoint(0); err != nil {
			t.Fatal(err)
		}
	}
	write(5 + r.IntN(20))
	if r.IntN(2) == 0 {
		sealEverything(t, s)
	}
	before := contents(t, dir)[FileName+"-wal"]
	write(2 + r.IntN(10))
	from, to := changedPart(before, contents(t, dir)[FileName+"-wal"])
	write(1 + r.IntN(10))

	files := contents(t, dir)
	log := []byte(files[FileName+"-wal"])
	for range 1 + r.IntN(3) {
		// A whole run of frames, a block of the disk, or one bit.
		at := max(from, walHeader) + r.IntN(to-max(from, walHeader))
		switch r.IntN(3) {
		case 0:
			clear(log[at:min(to, at+r.IntN(40)*testFrame)])
		case 1:
			clear(log[at-at%blockSize : at-at%blockSize+blockSize])
		default:
			log[at] ^= 1 << r.IntN(8)
		}
	}
	files[FileName+"-wal"] = string(log)

	into := openStore(t, t.TempDir(), alike)
	salvaged, err := Salvage(t.Context(), writeFiles(t, files), into)
	if err != nil {
		t.Fatal(err)
	}
	if len(salvaged.Problems) == 0 {
		return 0, 0 // The damage changed nothing, and the log is whole.
	}
	last := map[string]replica.Change{}
	for _, c := range changes(t, s, 0) {
		last[string(c.Key.Append(nil))] = c
	}
	var state replica.State
	if err := s.View(func(tx replica.Tx) (err error) { state, err = tx.State(); return err }); err != nil {
		t.Fatal(err)
	}
	for _, c := range changes(t, into, 0) {
		was := last[string(c.Key.Append(nil))]
		if c.Version.Doubtful() {
			doubtful++
			continue
		}
		if c.Version.N <= state.SealedThrough {
			continue
		}
		proven++
		t.Errorf("%s %s came back as edit %d, dead %t, and the last commit had edit %d, dead %t", c.Key.Table, c.Key.Values[0].Bytes, c.Version.N, c.Version.Dead, was.Version.N, was.Version.Dead)
	}
	return proven, doubtful
}
