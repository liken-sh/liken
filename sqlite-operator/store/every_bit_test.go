package store

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var bitsOfEach = flag.Int("bits", 1, "how many bits of each column of the sync tables a test flips, or 0 for all. With 1, half of the columns get it before a restart, and the others while the agent runs")

// place is one value of a sync table.
type place struct {
	table, column string
	row           int
	kind          string // typeof
	size          int    // in bits
}

// TestABitOfEverySyncTableIsRepaired flips bits of every column of every table of
// the agent. After each one, the store opens or says ErrDamaged, so that the
// agent fills it again, the copies settle, and no answer calls an edit durable
// that no other copy has.
func TestABitOfEverySyncTableIsRepaired(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newHistory(t)
	places := p.places("a")
	p.close()
	for _, restart := range []bool{false, true} {
		for i, at := range places {
			if *bitsOfEach == 1 && restart != (i%2 == 0) {
				continue
			}
			t.Run(fmt.Sprintf("%s.%s row %d restart %v", at.table, at.column, at.row, restart), func(t *testing.T) {
				t.Parallel()
				failed := map[string][]int{}
				for _, bit := range sample(at.size, restart) {
					if why := flipOne(t, at, bit, restart); why != "" {
						why = digits.ReplaceAllString(why, "#")
						failed[why] = append(failed[why], bit)
					}
				}
				for why, bits := range failed {
					t.Errorf("%s.%s, %s, bits %v: %.300s", at.table, at.column, at.kind, bits, why)
				}
			})
		}
	}
}

// sample gives the same bits of a value in each run.
func sample(size int, restart bool) []int {
	from := uint64(1)
	if restart {
		from = 2
	}
	bits := rand.New(rand.NewPCG(from, uint64(size))).Perm(size)
	if n := *bitsOfEach; n > 0 && n < size {
		return bits[:n]
	}
	return bits
}

// newHistory has rows of two writers, a deleted row, a lost record on every
// copy, and a copy that had two sites.
func newHistory(t *testing.T) *pair {
	p := newPair(t, "a", "b", "c")
	p.exec("a", `INSERT INTO t VALUES ('one', 'x'), ('two', 'x'), ('gone', 'x')`)
	p.deliver()
	p.must(p.restart("a", "another boot"))
	p.exec("b", `UPDATE t SET a = 'z'`)
	p.deliver()
	p.exec("a", `UPDATE t SET a = 'w'`)
	p.exec("a", `DELETE FROM t WHERE k = 'gone'`)
	p.deliver()
	p.exec("a", `INSERT INTO t VALUES ('lost', 'x')`)
	p.exec("b", `INSERT INTO t VALUES ('lost', 'y')`)
	p.deliver()
	p.round()
	p.round()
	if why := p.settled(); why != "" {
		t.Fatalf("before the flip: %s", why)
	}
	return p
}

func (p *pair) places(name string) (all []place) {
	c := p.n[name].program
	var tables []string
	p.must(each(c, func(r *sqlite3.Stmt) error { tables = append(tables, r.ColumnText(0)); return nil },
		`SELECT name FROM sqlite_schema WHERE type = 'table' AND name GLOB 'liken_*' ORDER BY name`))
	for _, table := range tables {
		columns := p.columns(name, table)
		row := 0
		p.must(each(c, func(r *sqlite3.Stmt) error {
			for i, column := range columns {
				at := place{table, column, row, r.ColumnType(i).String(), len(r.ColumnRawBlob(i)) * 8}
				if r.ColumnType(i) == sqlite3.INTEGER {
					at.size = 64
				}
				if at.size > 0 {
					all = append(all, at)
				}
			}
			row++
			return nil
		}, `SELECT * FROM `+quote(table)+` LIMIT 2`))
	}
	return all
}

func (p *pair) columns(name, table string) (columns []string) {
	p.must(each(p.n[name].program, func(r *sqlite3.Stmt) error { columns = append(columns, r.ColumnText(0)); return nil },
		`SELECT name FROM pragma_table_info(?)`, table))
	return columns
}

// flip changes one bit of a value, and reports false when SQLite cannot store
// the result, such as a second row with one key.
func (p *pair) flip(name string, at place, bit int) bool {
	c := p.n[name].program
	columns := p.columns(name, at.table)
	var set string
	var value any
	var where []string
	var args []any
	p.must(each(c, func(r *sqlite3.Stmt) error {
		for i, column := range columns {
			where = append(where, quote(column)+" IS ?")
			var is any
			switch r.ColumnType(i) {
			case sqlite3.INTEGER:
				is = r.ColumnInt64(i)
			case sqlite3.TEXT:
				is = r.ColumnText(i)
			case sqlite3.BLOB:
				is = slices.Clone(r.ColumnRawBlob(i))
			}
			args = append(args, is)
			if column != at.column {
				continue
			}
			set = quote(column) + " = ?"
			switch is := is.(type) {
			case int64:
				value = is ^ int64(uint64(1)<<bit)
			case string:
				b := []byte(is)
				b[bit/8%len(b)] ^= 1 << (bit % 8)
				set, value = quote(column)+" = CAST(? AS TEXT)", b
			case []byte:
				b := slices.Clone(is)
				b[bit/8%len(b)] ^= 1 << (bit % 8)
				value = b
			}
		}
		return nil
	}, `SELECT * FROM `+quote(at.table)+` LIMIT 1 OFFSET ?`, int64(at.row)))
	_, err := c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false)
	p.must(err)
	defer c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, true)
	p.must(c.Exec(`PRAGMA ignore_check_constraints = ON`))
	return do(c, `UPDATE `+quote(at.table)+` SET `+set+` WHERE `+strings.Join(where, " AND "), append([]any{value}, args...)...) == nil
}

// flipOne says which rule a flipped bit breaks.
func flipOne(t *testing.T, at place, bit int, restart bool) string {
	p := newHistory(t)
	defer p.close()
	if !p.flip("a", at, bit) {
		return ""
	}
	if restart {
		if err := p.restart("a", "another boot"); errors.Is(err, ErrDamaged) {
			return ""
		} else if errors.Is(err, ErrFormat) && at.column == "format" {
			return "" // a later version could have written the file, so a person decides
		} else if err != nil {
			return fmt.Sprintf("the copy does not open: %v", err)
		}
	}
	why := p.afterFlip()
	markers := p.text("a", `SELECT table_name FROM liken_lost WHERE reason = 'LostUnreadable'`)
	// A copy that starts with a damaged checksum cannot know which record that
	// was. It keeps a marker, also when a peer sends the record again.
	if why == "" && markers != "" && !(restart && at.column == "sum") {
		return "a marker is left for the table " + markers
	}
	return why
}

const answeredTooEarly = "the edit counts as durable, and no other copy has it"

// afterFlip writes a row on the damaged copy, and says which rule it breaks.
func (p *pair) afterFlip() string {
	a := p.n["a"]
	var site, seq int64
	if err := orOutOfMemory(func() error {
		if err := do(a.program, `INSERT INTO t VALUES ('new', 'x')`); err != nil {
			return err
		}
		return each(a.program, func(r *sqlite3.Stmt) error { site, seq = r.ColumnInt64(0), r.ColumnInt64(1); return nil }, `SELECT site, seq FROM liken_state`)
	}); err != nil {
		return fmt.Sprintf("a program cannot write: %v", err)
	}
	p.now++
	a.answers = nil
	p.take("a")(a.copy.Wait(p.now, 1, site, seq-1, seq))
	p.deliver()
	if len(a.answers) > 0 && a.answers[0].Err == nil && !strings.Contains(p.rows("b")+p.rows("c"), "new=x") {
		return answeredTooEarly
	}
	why := ""
	for range 6 {
		if err := p.failed["a"]; err != nil {
			if errors.Is(err, ErrDamaged) {
				return ""
			}
			if !errors.Is(err, replica.ErrWentBack) && !errors.Is(err, errContradiction) {
				return fmt.Sprintf("the agent stops: %v", err)
			}
			if err := p.restart("a", "another boot"); errors.Is(err, ErrDamaged) {
				return ""
			} else if err != nil {
				return fmt.Sprintf("the copy does not open again: %v", err)
			}
		}
		p.round()
		if why = p.settled(); why == "" {
			break
		}
	}
	if why == "" && !strings.Contains(p.rows("b"), "new=x") {
		why = "the new edit is gone"
	}
	if a, b := p.lostEdits("a"), p.lostEdits("b"); why == "" && a != b {
		why = "the lost records that a program reads differ:\n" + a + "and\n" + b
	}
	return why
}

const readLost = `SELECT concat_ws(' ', day, reason, table_name, key, dead, contents, at, site, n, hex(sum)) || char(10) FROM liken_lost`

// lost is what a program reads in liken_lost.
func (p *pair) lost(name string) string { return p.text(name, readLost+` ORDER BY sum`) }

// lostEdits leaves out the markers, which each copy has for itself.
func (p *pair) lostEdits(name string) string {
	return p.text(name, readLost+` WHERE reason <> 'LostUnreadable' ORDER BY sum`)
}
