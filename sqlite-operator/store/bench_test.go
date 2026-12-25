package store

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const benchSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, title TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0, note TEXT)`

// reportLoad puts the load of the machine beside the result, because other
// work on the machine changes the numbers.
func reportLoad(b *testing.B) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		b.Fatal(err)
	}
	load, err := strconv.ParseFloat(strings.Fields(string(data))[0], 64)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(load, "load")
}

func fill(b *testing.B, c *sqlite3.Conn, rows int) {
	b.Helper()
	must(b, c, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
		INSERT INTO t SELECT hex(randomblob(16)), 'the title of row ' || i, i, 'a note of some length' FROM n`, rows))
}

// plainFile is the same table with no triggers.
func plainFile(b *testing.B) *sqlite3.Conn {
	c, err := sqlite3.Open(b.TempDir() + "/plain.sqlite")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { c.Close() })
	must(b, c, `PRAGMA journal_mode = WAL; `+benchSchema)
	return c
}

func targets(b *testing.B) map[string]*sqlite3.Conn {
	dir := b.TempDir()
	openStore(b, dir, benchSchema)
	return map[string]*sqlite3.Conn{"plain": plainFile(b), "copy": program(b, dir)}
}

func BenchmarkCommitOfOneRow(b *testing.B) {
	for name, c := range targets(b) {
		b.Run(name, func(b *testing.B) {
			must(b, c, `PRAGMA synchronous = NORMAL`)
			for b.Loop() {
				must(b, c, `INSERT INTO t VALUES (hex(randomblob(16)), 'a title', 1, 'a note')`)
			}
			reportLoad(b)
		})
	}
}

// A program that keeps its statement does not compile the triggers again for
// each commit.
func BenchmarkCommitWithAPreparedStatement(b *testing.B) {
	for name, c := range targets(b) {
		b.Run(name, func(b *testing.B) {
			must(b, c, `PRAGMA synchronous = NORMAL`)
			stmt, _, err := c.Prepare(`INSERT INTO t VALUES (hex(randomblob(16)), 'a title', 1, 'a note')`)
			if err != nil {
				b.Fatal(err)
			}
			defer stmt.Close()
			for b.Loop() {
				if err := stmt.Exec(); err != nil {
					b.Fatal(err)
				}
			}
			reportLoad(b)
		})
	}
}

func BenchmarkBulkInsert(b *testing.B) {
	const rows = 300_000
	for name, c := range targets(b) {
		b.Run(name, func(b *testing.B) {
			must(b, c, `PRAGMA synchronous = NORMAL`)
			for b.Loop() {
				fill(b, c, rows)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/rows, "ns/row")
			reportLoad(b)
		})
	}
}

// sealInBatches seals every row, as the agent does, so programs can write
// between two batches. Leaf entries can land all over the index even when
// the shadow rows are adjacent. Without a checkpoint the log grew to
// 13 GB for a million rows, and each read of a page searched all of it.
func sealInBatches(b *testing.B, s *Store, rows int) {
	for after, done := int64(0), false; !done; {
		if err := s.Update(func(tx replica.Tx) (err error) {
			n := 0
			walk := tx.Changes(after, func(c replica.Change) bool {
				err = tx.Seal(c.Key, c.Seq, c.Row.Sum())
				after = c.Seq
				n++
				return err == nil && n < rows
			})
			done = n < rows
			return cmp.Or(err, walk)
		}); err != nil {
			b.Fatal(err)
		}
		if _, err := s.Checkpoint(0); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMillionRows measures what an agent does with a large copy: the
// seal of every row, the start in the same boot and in a new one, which
// checks the file, the tree of fingerprints from the stored checksums, and
// the checksums of all rows from their contents.
func BenchmarkMillionRows(b *testing.B) {
	const rows = 1_000_000
	dir := b.TempDir()
	s, c, meter := measureFile(b, dir, benchSchema)
	fill(b, c, rows)
	b.Run("seal", func(b *testing.B) {
		meter.bytes = 0
		for b.Loop() {
			sealInBatches(b, s, 5000)
		}
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/rows, "ns/row")
		b.ReportMetric(float64(meter.bytes)/float64(b.N)/rows, "wal-B/row")
		reportLoad(b)
	})
	if _, err := s.Checkpoint(0); err != nil {
		b.Fatal(err)
	}
	b.Run("fingerprint", func(b *testing.B) {
		for b.Loop() {
			var tree [1 << 16]replica.Sum
			if err := s.View(func(tx replica.Tx) error {
				return tx.Sums(func(leaf uint16, sum replica.Sum) {
					for i := range sum {
						tree[leaf][i] ^= sum[i]
					}
				})
			}); err != nil {
				b.Fatal(err)
			}
		}
		reportLoad(b)
	})
	b.Run("checksum of all contents", func(b *testing.B) {
		for b.Loop() {
			wrong := 0
			if err := s.View(func(tx replica.Tx) error {
				return tx.Changes(0, func(c replica.Change) bool {
					if c.Sum != c.Row.Sum() {
						wrong++
					}
					return true
				})
			}); err != nil || wrong > 0 {
				b.Fatal(wrong, err)
			}
		}
		reportLoad(b)
	})
	b.Run("one leaf", func(b *testing.B) {
		for b.Loop() {
			if err := s.View(func(tx replica.Tx) error {
				return tx.Leaf(77, func(replica.Listed) bool { return true })
			}); err != nil {
				b.Fatal(err)
			}
		}
		reportLoad(b)
	})
	for name, boot := range map[string]func(int) string{
		"start in the same boot": func(int) string { return testBoot },
		"start in a new boot":    func(i int) string { return fmt.Sprint("boot-", i) },
	} {
		b.Run(name, func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				s, err := Open(b.Context(), Options{Dir: dir, BootID: boot(i)})
				if err != nil {
					b.Fatal(err)
				}
				s.Close()
			}
			reportLoad(b)
		})
	}
}

func BenchmarkSalvage(b *testing.B) {
	const rows = 200_000
	dir, aside := b.TempDir(), b.TempDir()
	s := openStore(b, dir, benchSchema)
	fill(b, program(b, dir), rows)
	sealInBatches(b, s, 5000)
	if err := setAside(b.Context(), dir, aside); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		found, err := Salvage(b.Context(), aside, openStore(b, b.TempDir(), benchSchema))
		if err != nil || found.Rows != rows {
			b.Fatal(found, err)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/rows, "ns/row")
	reportLoad(b)
}
