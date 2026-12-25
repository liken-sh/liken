package store

import (
	"cmp"
	"flag"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var modelSeeds = flag.Int("model.seeds", 2, "how many seeds the model test runs")

var modelFrom = flag.Uint64("model.from", 0, "the first seed of the model test")

// The tables of the model test have the names, keys, and types that are easy
// to get wrong.
const modelSchema = `
CREATE TABLE "we""ird [t]" ("k ey" TEXT NOT NULL PRIMARY KEY, "new", "old" TEXT COLLATE NOCASE DEFAULT 'd', "sel;ect" REAL, n INTEGER NOT NULL DEFAULT 3 CHECK (n <> 2));
CREATE TABLE pair (site NOT NULL, v, n NOT NULL, at NOT NULL, PRIMARY KEY (n, site, at)) WITHOUT ROWID;
CREATE INDEX pair_v ON pair(v);
CREATE TABLE numbers (id INTEGER NOT NULL PRIMARY KEY, excluded BLOB) WITHOUT ROWID;
CREATE TABLE only_key (a REAL NOT NULL, x ANY NOT NULL, PRIMARY KEY (a, x) ON CONFLICT REPLACE) STRICT;
CREATE TABLE "new" (liquid NUMERIC NOT NULL PRIMARY KEY, "table" INTEGER)`

func whole(i int64) replica.Value { return replica.Value{Type: replica.Integer, Integer: i} }
func float(f float64) replica.Value {
	return replica.Value{Type: replica.Real, Real: f}
}
func str(s string) replica.Value { return replica.Value{Type: replica.Text, Bytes: []byte(s)} }
func blob(s string) replica.Value {
	return replica.Value{Type: replica.Blob, Bytes: []byte(s)}
}

var modelValues = []replica.Value{
	whole(-1), whole(0), whole(1), whole(2), whole(1<<53 + 1), whole(math.MaxInt64), whole(math.MinInt64),
	float(0), float(math.Copysign(0, -1)), float(1), float(1.5), float(1e300), float(math.Inf(1)), float(math.Inf(-1)), float(math.MinInt64), float(1 << 53),
	str(""), str("1"), str("1.0"), str("a"), str("A"), str("a\x00b"), str("a\x00c"), str("\xff\xfe"), str("é"),
	blob(""), blob("1"), blob("a"), blob("\x00\xff"), {},
}

// edit is one change that must make one version.
type edit struct {
	key  replica.Key
	dead bool
	same bool // the program wrote the contents that were there
}

type modelRow struct {
	key     replica.Key
	version replica.Version
	seq     int64
	sum     replica.Sum
	sealed  bool
}

// model is what the shadow tables must contain, computed with replica.Next.
type model struct {
	site, seq int64
	rows      map[string]modelRow
}

func (m model) clone() model {
	m.rows = maps.Clone(m.rows)
	return m
}

func (m model) after(edits []edit, now int64) model {
	m = m.clone()
	for _, e := range edits {
		id := string(e.key.Append(nil))
		row, had := m.rows[id]
		if e.same && !row.version.Doubtful() {
			continue
		}
		m.seq++
		var old *replica.Version
		if had {
			old = &row.version
		}
		row.key, row.seq, row.sealed = e.key, m.seq, false
		row.version = replica.Next(old, now, m.site, m.seq, e.dead, nil)
		m.rows[id] = row
	}
	return m
}

func show(values []replica.Value) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = [...]string{"null", fmt.Sprint(v.Integer), fmt.Sprintf("%#v", v.Real), fmt.Sprintf("%q", v.Bytes), fmt.Sprintf("x%q", v.Bytes)}[v.Type]
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (r modelRow) String() string {
	return fmt.Sprintf("%s %s at %d site %d n %d lo %d past %v dead %t seq %d sealed %t sum %x",
		r.key.Table, show(r.key.Values), r.version.At, r.version.Site, r.version.N, r.version.From, r.version.Past, r.version.Dead, r.seq, r.sealed, r.sum[:4])
}

// world runs each statement on the copy, as a program, and on a plain
// database with the same schema. A hook of the plain database says which
// rows changed, so the triggers have a reference that is not a trigger.
type world struct {
	*testing.T
	r         *rand.Rand
	store     *Store
	program   *sqlite3.Conn
	plain     *sqlite3.Conn
	recursive bool

	model  model
	saved  []model // the states to return to: the transaction, then the savepoints
	edits  []edit
	delete bool // whether the present statement is a DELETE
	others int64
	log    []string
}

func newWorld(t *testing.T, seed uint64) *world {
	dir := t.TempDir()
	w := &world{T: t, r: rand.New(rand.NewPCG(seed, 0)), store: openStore(t, dir, modelSchema), program: program(t, dir), others: 1 << 40}
	var err error
	if w.plain, err = sqlite3.Open(":memory:"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.plain.Close() })
	for _, table := range w.store.schema.Tables {
		must(t, w.plain, table.sql)
		// SQLite visits the rows in another order when a table has no
		// trigger, and the order decides the counters.
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			must(t, w.plain, fmt.Sprintf("CREATE TRIGGER %s AFTER %s ON %s BEGIN SELECT 1; END", quote(event+table.Name), event, quote(table.Name)))
		}
	}
	w.recursive = seed%2 == 1
	for _, c := range []*sqlite3.Conn{w.program, w.plain} {
		must(t, c, fmt.Sprintf("PRAGMA recursive_triggers = %t", w.recursive))
	}
	w.plain.PreUpdateHook(w.changed)
	state, err := w.store.state()
	if err != nil {
		t.Fatal(err)
	}
	w.model = model{site: state.Site, seq: state.Seq, rows: map[string]modelRow{}}
	return w
}

// changed turns what SQLite did to the plain table into edits.
func (w *world) changed(d sqlite3.PreUpdateData) {
	t := w.store.tables[d.Table]
	read := func(from func(int) (sqlite3.Value, error)) map[string]replica.Value {
		values := map[string]replica.Value{}
		for i, name := range t.order {
			v, err := from(i)
			if err != nil {
				w.Fatal(err)
			}
			values[name] = valueOf(v)
		}
		return values
	}
	key := func(values map[string]replica.Value) replica.Key {
		k := replica.Key{Table: t.Name}
		for _, c := range t.Key {
			k.Values = append(k.Values, values[c.Name])
		}
		return canonicalKey(k)
	}
	switch d.Op {
	case sqlite3.AUTH_INSERT:
		w.edits = append(w.edits, edit{key: key(read(d.New))})
	case sqlite3.AUTH_DELETE:
		// SQLite reports the rows that REPLACE removes to a trigger only
		// with recursive_triggers on.
		if w.delete || w.recursive {
			w.edits = append(w.edits, edit{key: key(read(d.Old)), dead: true})
		}
	case sqlite3.AUTH_UPDATE:
		before, after := read(d.Old), read(d.New)
		from, to := key(before), key(after)
		if string(from.Append(nil)) != string(to.Append(nil)) {
			w.edits = append(w.edits, edit{key: from, dead: true}, edit{key: to})
			return
		}
		changed := slices.ContainsFunc(t.Columns, func(c Column) bool { return !before[c.Name].Equal(after[c.Name]) })
		w.edits = append(w.edits, edit{key: to, same: !changed})
	}
}

func valueOf(v sqlite3.Value) replica.Value {
	switch v.Type() {
	case sqlite3.INTEGER:
		return whole(v.Int64())
	case sqlite3.FLOAT:
		return float(v.Float())
	case sqlite3.TEXT:
		return str(string(v.RawText()))
	case sqlite3.BLOB:
		return blob(string(v.RawBlob()))
	}
	return replica.Value{}
}

// execute binds the values with no change, unlike bindValue.
func execute(c *sqlite3.Conn, sql string, values []replica.Value) error {
	stmt, _, err := c.Prepare(sql)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, v := range values {
		switch v.Type {
		case replica.Real:
			err = stmt.BindFloat(i+1, v.Real)
		default:
			err = bindValue(stmt, i+1, v)
		}
		if err != nil {
			return err
		}
	}
	return stmt.Exec()
}

// run executes one statement on both databases and checks every shadow row.
func (w *world) run(sql string, values ...replica.Value) {
	w.Helper()
	w.log = append(w.log, sql+" "+show(values))
	w.edits, w.delete = nil, strings.HasPrefix(sql, "DELETE")
	start := w.model
	plain := execute(w.plain, sql, values)
	before := time.Now().UnixMilli()
	got := execute(w.program, sql, values)
	after := time.Now().UnixMilli()
	if fmt.Sprint(plain) != fmt.Sprint(got) {
		w.fail("the program got the error %v, and the plain database %v", got, plain)
	}
	if got != nil && (!strings.Contains(sql, " OR FAIL ") || strings.Contains(got.Error(), "cannot store")) {
		// SQLite undid the statement, or the whole transaction. OR FAIL keeps
		// the rows before the error, except for a wrong type in a STRICT table.
		w.edits = nil
		if w.program.GetAutocommit() && len(w.saved) > 0 {
			start, w.saved = w.saved[0], nil
		}
	}
	shadow := w.shadow()
	problem := ""
	for now := before; now <= after; now++ {
		w.model = start.after(w.edits, now)
		if problem = w.difference(shadow); problem == "" {
			return
		}
	}
	w.fail("%s\nthe edits are %+v", problem, w.edits)
}

func (w *world) fail(format string, args ...any) {
	w.Helper()
	w.Fatalf("after\n  %s\n%s", strings.Join(w.log[max(0, len(w.log)-12):], "\n  "), fmt.Sprintf(format, args...))
}

// shadow reads the shadow tables on the connection of the program, which
// sees its open transaction.
func (w *world) shadow() map[string]modelRow {
	rows := map[string]modelRow{}
	for _, t := range w.store.tables {
		err := each(w.program, func(row *sqlite3.Stmt) error {
			r := modelRow{
				key: replica.Key{Table: t.Name},
				version: replica.Version{
					Stamp: replica.Stamp{At: row.ColumnInt64(0), Site: row.ColumnInt64(1), N: row.ColumnInt64(2)},
					From:  row.ColumnInt64(3), Past: parsePast(row.ColumnText(4)), Dead: row.ColumnBool(5),
				},
				seq: row.ColumnInt64(6), sum: sumColumn(row, 7), sealed: row.ColumnBool(8),
			}
			for i := range t.Key {
				r.key.Values = append(r.key.Values, canonicalKeyValue(columnValue(row, 9+i)))
			}
			rows[string(r.key.Append(nil))] = r
			return nil
		}, "SELECT liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_seq, liken_sum, liken_sealed, "+
			keyList(t.Table, "")+" FROM "+quote(shadowName(t.Name)))
		if err != nil {
			w.Fatal(err)
		}
	}
	return rows
}

func (w *world) difference(shadow map[string]modelRow) string {
	for id, want := range w.model.rows {
		got, ok := shadow[id]
		if !ok {
			return "no shadow row, want " + want.String()
		}
		if got.String() != want.String() {
			return "got  " + got.String() + "\nwant " + want.String()
		}
	}
	for id, got := range shadow {
		if _, ok := w.model.rows[id]; !ok {
			return "a shadow row too many: " + got.String()
		}
	}
	return ""
}

func pick[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

func (w *world) value() replica.Value { return pick(w.r, modelValues) }

func (w *world) table() *table {
	return w.store.tables[pick(w.r, w.store.schema.Tables).Name]
}

// where is a condition that finds some rows, and its values.
func (w *world) where(t *table) (string, []replica.Value) {
	column := quote(pick(w.r, t.order))
	switch w.r.IntN(4) {
	case 0:
		return "", nil
	case 1:
		return " WHERE " + column + " > ?", []replica.Value{w.value()}
	default:
		return " WHERE " + column + " = ?", []replica.Value{w.value()}
	}
}

func (w *world) insert() {
	t := w.table()
	names, values, tuples := []string{}, []replica.Value{}, []string{}
	columns := slices.Clone(t.order)
	if last := t.column(columns[len(columns)-1]); w.r.IntN(3) == 0 && slices.ContainsFunc(t.Columns, func(c Column) bool { return c.Name == last.Name }) {
		columns = columns[:len(columns)-1] // The default fills it.
	}
	for _, c := range columns {
		names = append(names, quote(c))
	}
	for range 1 + w.r.IntN(3) {
		tuples = append(tuples, "("+places(len(columns))+")")
		for range columns {
			values = append(values, w.value())
		}
	}
	verb, tail := pick(w.r, []string{"INSERT INTO ", "INSERT OR REPLACE INTO ", "INSERT OR IGNORE INTO ", "INSERT OR FAIL INTO ", "INSERT OR ABORT INTO ", "INSERT OR ROLLBACK INTO "}), ""
	if w.r.IntN(3) == 0 {
		tail = " ON CONFLICT DO NOTHING"
		if len(t.Columns) > 0 {
			c := quote(pick(w.r, t.Columns).Name)
			tail = " ON CONFLICT(" + keyList(t.Table, "") + ") DO UPDATE SET " + c + " = excluded." + c
		}
	}
	w.run(verb+quote(t.Name)+" ("+strings.Join(names, ", ")+") VALUES "+strings.Join(tuples, ", ")+tail, values...)
}

func (w *world) update() {
	t := w.table()
	verb := pick(w.r, []string{"UPDATE ", "UPDATE OR REPLACE ", "UPDATE OR IGNORE ", "UPDATE OR FAIL ", "UPDATE OR ABORT ", "UPDATE OR ROLLBACK "}) + quote(t.Name) + " SET "
	column := quote(pick(w.r, t.order))
	where, values := w.where(t)
	key := quote(pick(w.r, t.Key).Name)
	switch w.r.IntN(8) {
	case 6, 7: // The new value can be equal to the old one in SQL.
		change := pick(w.r, []string{"upper(%s)", "lower(%s)", "CAST(%s AS TEXT)", "CAST(%s AS INTEGER)", "%s + 0.0"})
		w.run(verb+column+" = "+fmt.Sprintf(change, column)+where, values...)
	case 0:
		w.run(verb+column+" = "+column+where, values...)
	case 1: // Two keys change places. Only the second row can fail.
		a, b := w.value(), w.value()
		w.run(verb+key+" = CASE "+key+" WHEN ?1 THEN ?2 ELSE ?1 END WHERE "+key+" IN (?1, ?2)", a, b)
	case 2:
		w.run(verb+key+" = "+pick(w.r, []string{"-" + key, key + " + 1", key + " - 1", key + " || ''"})+where, values...)
	default:
		w.run(verb+column+" = ?"+where, append([]replica.Value{w.value()}, values...)...)
	}
}

func (w *world) remove() {
	t := w.table()
	where, values := w.where(t)
	w.run("DELETE FROM "+quote(t.Name)+where, values...)
}

// transaction opens, nests, or ends a transaction.
func (w *world) transaction() {
	depth := len(w.saved)
	switch choice := w.r.IntN(5); {
	case depth == 0:
		w.run("BEGIN")
		w.saved = []model{w.model}
	case choice == 0:
		w.run("COMMIT")
		w.saved = nil
	case choice == 1:
		back := w.saved[0]
		w.reset(back)
		w.run("ROLLBACK")
		w.saved = nil
	case choice == 2 && depth > 1:
		w.reset(w.saved[depth-1])
		w.run(fmt.Sprintf("ROLLBACK TO s%d", depth-1))
	case choice == 3 && depth > 1:
		w.run(fmt.Sprintf("RELEASE s%d", depth-1))
		w.saved = w.saved[:depth-1]
	default:
		w.run(fmt.Sprintf("SAVEPOINT s%d", depth))
		w.saved = append(w.saved, w.model)
	}
}

func (w *world) reset(to model) { w.model = to.clone() }

// agent does what the replication does between two transactions of the
// program: it merges a version of another site, seals a row, or takes a new
// site.
func (w *world) agent() {
	if len(w.saved) > 0 || len(w.model.rows) == 0 {
		return
	}
	ids := slices.Sorted(maps.Keys(w.model.rows))
	row := w.model.rows[pick(w.r, ids)]
	if w.r.IntN(2) == 0 {
		row = w.model.rows[ids[0]] // One row gets a long history.
	}
	err := w.store.Update(func(tx replica.Tx) error {
		current, _, err := tx.Row(row.key)
		if err != nil {
			return err
		}
		switch w.r.IntN(4) {
		case 0:
			w.model.site = NewSite()
			state, err := tx.State()
			state.Site = w.model.site
			return cmp.Or(err, tx.SetState(state))
		case 1:
			row.sum, row.sealed = current.Row.Sum(), true
			return tx.Seal(row.key, row.seq, row.sum)
		default:
			w.others++
			now := time.Now().UnixMilli() + w.r.Int64N(4000) - 2000
			// A peer can send back an edit of this copy with a higher n
			// than the counter, after the file went back in time.
			site := pick(w.r, []int64{11, 12, 13, w.model.site})
			v := replica.Next(&current.Version, now, site, w.others, false, current.Version.Columns)
			if current.Version.Dead {
				v.Dead = true
			}
			w.model.seq++
			if w.r.IntN(3) == 0 { // The row was damaged.
				v = replica.Version{Stamp: replica.Stamp{At: -now, Site: w.model.site, N: w.model.seq}, From: w.model.seq, Dead: v.Dead, Columns: v.Columns}
			}
			row.version, row.seq, row.sealed = v, w.model.seq, true
			row.sum = replica.Row{Key: row.key, Version: v}.Sum()
			// A merge writes the integer 0 where a program left a negative
			// zero, so the plain database needs the merged values too.
			writeRow(w, w.plain, w.store.tables[row.key.Table], row.key, v.Dead, v.Columns)
			return tx.Put(replica.Row{Key: row.key, Version: v})
		}
	})
	if err != nil {
		w.fail("the agent: %v", err)
	}
	row.version.Columns = nil
	w.model.rows[string(row.key.Append(nil))] = row
	w.log = append(w.log, "the agent changed "+row.String())
	if problem := w.difference(w.shadow()); problem != "" {
		w.fail("%s", problem)
	}
}

// contents checks each row of the store against the plain database.
func (w *world) contents() {
	want := map[string]string{}
	for _, t := range w.store.tables {
		err := each(w.plain, func(row *sqlite3.Stmt) error {
			key := replica.Key{Table: t.Name}
			values := map[string]replica.Value{}
			for i, name := range t.order {
				values[name] = t.column(name).read(row, i)
			}
			for _, k := range t.Key {
				key.Values = append(key.Values, values[k.Name])
			}
			var columns []replica.Column
			for _, i := range t.sorted {
				c := t.Columns[i]
				if c.Default == nil || !values[c.Name].Equal(*c.Default) {
					columns = append(columns, replica.Column{Name: c.Name, Value: values[c.Name]})
				}
			}
			want[string(key.Append(nil))] = fmt.Sprintf("%+v", columns)
			return nil
		}, "SELECT "+strings.Join(quoteAll(t.order), ", ")+" FROM "+quote(t.Name))
		if err != nil {
			w.Fatal(err)
		}
	}
	err := w.store.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(c replica.Change) bool {
			id := string(c.Key.Append(nil))
			got, exists := want[id]
			delete(want, id)
			if exists == c.Version.Dead || exists && got != fmt.Sprintf("%+v", c.Version.Columns) {
				w.fail("the store has %+v, the plain database %s (%t)", c.Row, got, exists)
			}
			if sum := c.Row.Sum(); c.Sealed && c.Sum != sum {
				w.fail("the sealed row %+v has the checksum %x, and its contents %x", c.Row, c.Sum, sum)
			}
			return true
		})
	})
	if err != nil || len(want) > 0 {
		w.fail("the error is %v, and the store does not have %q", err, want)
	}
}

func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = quote(n)
	}
	return out
}

func TestTriggersMatchTheModel(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	var longest atomic.Int64
	t.Run("seeds", func(t *testing.T) {
		for i := range *modelSeeds {
			seed := *modelFrom + uint64(i)
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				runs := int64(runModel(newWorld(t, seed)))
				for old := longest.Load(); old < runs && !longest.CompareAndSwap(old, runs); old = longest.Load() {
				}
			})
		}
	})
	// A few seeds do not reach the limit. The number of `make deep` does.
	if got := longest.Load(); *modelSeeds >= 16 && got != replica.MaxPast {
		t.Errorf("the longest history has %d runs, so the test never reached the limit of %d", got, replica.MaxPast)
	}
}

// runModel returns the most earlier runs that a row had.
func runModel(w *world) (longest int) {
	steps := []func(){w.insert, w.insert, w.insert, w.update, w.update, w.update, w.remove, w.transaction, w.transaction, w.agent, w.agent}
	for range 400 {
		pick(w.r, steps)()
		if len(w.saved) == 0 {
			w.contents()
		}
		for _, row := range w.model.rows {
			longest = max(longest, len(row.version.Past))
		}
	}
	return longest
}
