package store

import (
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func TestEachLostRecordIsInOnePage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const records = 50
	s := openStore(t, t.TempDir(), small)
	for n := range int64(records) {
		lose(t, s, replica.Row{Key: replica.Key{Table: "t", Values: []replica.Value{str(fmt.Sprint(n))}}, Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: n + 1}, From: n + 1}})
	}
	for _, c := range []struct{ limit, pages int }{{7, 8}, {records - 1, 2}, {records, 2}, {records + 1, 1}} {
		t.Run(fmt.Sprint(c.limit), func(t *testing.T) {
			seen, pages := map[replica.Sum]int{}, 0
			var after []byte
			for whole := false; !whole; pages++ {
				if err := s.View(func(tx replica.Tx) (err error) {
					after, whole, err = tx.CheckLost(after, c.limit, func(r replica.CheckedRecord) { seen[r.Sum]++ })
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			for sum, n := range seen {
				if n != 1 {
					t.Errorf("the record %x was in %d pages", sum, n)
				}
			}
			if len(seen) != records || pages != c.pages {
				t.Errorf("got %d records in %d pages, want %d in %d", len(seen), pages, records, c.pages)
			}
		})
	}
}

// The scrub drops a record whose checksum has another length or type, and a peer
// sends it again. The next scrub then has nothing to do.
func TestARecordWithAChecksumOfAnotherLengthComesFromAPeer(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, sum := range []string{`x''`, `substr(sum, 1, 15)`, `CAST(sum || x'00' AS BLOB)`, `CAST(hex(sum) AS TEXT)`, `7`} {
		t.Run(sum, func(t *testing.T) {
			p := newPair(t, "a", "b", "c")
			p.exec("a", `INSERT INTO t VALUES ('one', 'x')`)
			p.exec("b", `INSERT INTO t VALUES ('one', 'y')`)
			p.deliver()
			p.round()
			if n := count(t, p.n["a"].program, `SELECT count(*) FROM liken_lost`); n != 1 {
				t.Fatalf("the copy has %d lost records, want 1", n)
			}
			p.damage("a", `UPDATE liken_lost SET sum = `+sum)
			p.round()
			p.round()
			if a, b := p.lost("a"), p.lost("b"); a != b {
				t.Errorf("the copy has the records\n%s, and its peer has\n%s", a, b)
			}
			alerts := p.n["a"].alerts[replica.AlertDamagedLost]
			p.round()
			if again := p.n["a"].alerts[replica.AlertDamagedLost]; alerts != 1 || again != 1 {
				t.Errorf("got %d alerts, and %d after another scrub, want 1", alerts, again)
			}
		})
	}
}
