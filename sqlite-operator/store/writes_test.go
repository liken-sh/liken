package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// BenchmarkWrites runs the phases of plan 06 on one file. Use -benchtime=1x
// and -count=5 so each sample starts with a fresh file and a fresh cache.
func BenchmarkWrites(b *testing.B) {
	for _, key := range []string{"text", "integer"} {
		for _, target := range []string{"plain", "copy"} {
			b.Run(key+"/"+target, func(b *testing.B) {
				schema, k := benchSchema, "hex(randomblob(16))"
				if key == "integer" {
					schema = strings.Replace(benchSchema, "k TEXT", "k INTEGER", 1) + " WITHOUT ROWID"
					k = "i"
				}
				s, c, m := measureFile(b, b.TempDir(), schema)
				if target == "plain" {
					for _, tr := range triggers(s.tables["t"].Table) {
						must(b, c, "DROP TRIGGER "+quote(tr.name))
					}
					must(b, c, "DROP TABLE liken_sync_t")
				}
				cost := writeCost{b: b, c: c, meter: m, totals: map[string]float64{}}
				for b.Loop() {
					b.StopTimer()
					// The agent connection clears the fixture without leaving tombstones.
					must(b, s.writer.c, "DELETE FROM t")
					if target == "copy" {
						must(b, s.writer.c, "DELETE FROM liken_sync_t")
					}
					b.StartTimer()
					cost.run(k, s, target == "copy")
				}
				for unit, total := range cost.totals {
					b.ReportMetric(total/float64(b.N), unit)
				}
				reportLoad(b)
			})
		}
	}
}

type writeCost struct {
	b      *testing.B
	c      *sqlite3.Conn
	meter  *walMeter
	totals map[string]float64
}

func (w writeCost) measure(name string, rows int, write func()) {
	if _, _, err := w.c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE); err != nil {
		w.b.Fatal(err)
	}
	w.meter.bytes = 0
	start := time.Now()
	write()
	w.totals[name+"-ns/row"] += float64(time.Since(start).Nanoseconds()) / float64(rows)
	w.totals[name+"-wal-B/row"] += float64(w.meter.bytes) / float64(rows)
}

func (w writeCost) run(key string, s *Store, replicated bool) {
	const rows = 14_000
	const commits = 400
	insert := "INSERT INTO t(k,position,title,note) SELECT " + key + ",i,'the title of row ' || i,'a note of some length' FROM "
	bulk := fmt.Sprintf("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<%d) ", rows) + insert + "n"
	w.measure("bulk-insert", rows, func() { must(w.b, w.c, bulk) })
	if replicated {
		w.measure("seal", rows, func() { sealInBatches(w.b, s, 5000) })
	}
	var ids []any
	err := each(w.c, func(st *sqlite3.Stmt) error {
		if st.ColumnType(0) == sqlite3.TEXT {
			ids = append(ids, st.ColumnText(0))
		} else {
			ids = append(ids, st.ColumnInt64(0))
		}
		return nil
	}, "SELECT k FROM t WHERE position <= ?", int64(commits))
	if err != nil || len(ids) != commits {
		w.b.Fatal(len(ids), err)
	}
	args := make([]any, commits)
	for i := range args {
		args[i] = int64(rows + 1 + i)
	}
	w.single("insert", insert+"(SELECT ? AS i)", args)
	w.single("update", "UPDATE t SET position=position+1 WHERE k=?", ids)
	w.single("delete", "DELETE FROM t WHERE k=?", ids)
	w.measure("bulk-update", rows, func() { must(w.b, w.c, "UPDATE t SET position=position+1") })
}

func (w writeCost) single(name, sql string, keys []any) {
	stmt, _, err := w.c.Prepare(sql)
	if err != nil {
		w.b.Fatal(err)
	}
	defer stmt.Close()
	w.measure(name, len(keys), func() {
		for _, key := range keys {
			if err := run(stmt, nil, key); err != nil {
				w.b.Fatal(err)
			}
			if w.c.Changes() != 1 {
				w.b.Fatalf("%s changed %d rows", name, w.c.Changes())
			}
		}
	})
}
