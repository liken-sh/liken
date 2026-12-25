package store

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var everyFault = flag.Bool("faults.every", false, "let each read and write of the disk fail, once and from then on, and stop at each step. Without it, only the first one at each place in the code fails, and the test stops at every second place")

// fault happens when it is used for the time with the number at, and with stays
// also every later time.
type fault struct {
	at, used int
	stays    bool
	// places are the calls in this package that led to a use, and first has the
	// number of the first use at each of them.
	places map[string]bool
	first  []int
}

func (f *fault) happens() bool {
	f.used++
	if f.places != nil {
		if at := callers(); *everyFault || !f.places[at] {
			f.places[at] = true
			f.first = append(f.first, f.used)
		}
	}
	return f.used == f.at || f.stays && f.at > 0 && f.used > f.at
}

func callers() string {
	calls := make([]uintptr, 512)
	frames := runtime.CallersFrames(calls[:runtime.Callers(1, calls)])
	var at strings.Builder
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.File, "/store/") && !strings.HasSuffix(frame.File, "_test.go") {
			fmt.Fprintf(&at, "%s:%d ", filepath.Base(frame.File), frame.Line)
		}
		if !more {
			return at.String()
		}
	}
}

// stopping is a context that ends when somebody asks it for the time with the
// number of the fault. SQLite asks at each step of a statement.
type stopping struct {
	context.Context
	mu    sync.Mutex
	fault fault
}

func (s *stopping) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault.happens() {
		return context.Canceled
	}
	return s.Context.Err()
}

const failingSchema = `CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, x TEXT NOT NULL DEFAULT ''); CREATE INDEX byx ON t(x);
CREATE TABLE w (a INTEGER NOT NULL PRIMARY KEY, x TEXT) WITHOUT ROWID`

// failingImage has sealed and unsent rows, deletions, lost records, and a log
// that is not in the database yet.
func failingImage(t *testing.T, more string) map[string][]byte {
	t.Helper()
	d := newDisk(t)
	s, err := open(t.Context(), Options{Schema: readSchema(t, failingSchema), BootID: testBoot}, diskFiles{d})
	if err != nil {
		t.Fatal(err)
	}
	p, err := openProgram(diskFiles{d}.name())
	if err != nil {
		t.Fatal(err)
	}
	must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60) INSERT INTO t SELECT 'key' || i, hex(zeroblob(300)) FROM n;
		INSERT INTO w SELECT rowid, x FROM t`)
	sealAll(t, s)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	must(t, p, `UPDATE t SET x = 'later' WHERE rowid < 9; DELETE FROM w WHERE a < 9`)
	if err := s.Update(func(tx replica.Tx) error {
		return errors.Join(tx.AddLost(replica.LostRecord{Row: remote("gone", 5), Day: 20000, Reason: replica.LostToLaterEdit}),
			tx.AddLost(replica.LostRecord{Row: remote("old", 5), Day: 10000, Reason: replica.LostToLaterEdit}))
	}); err != nil {
		t.Fatal(err)
	}
	if more != "" {
		must(t, p, more)
	}
	image := map[string][]byte{}
	for name, data := range d.files {
		image[name] = slices.Clone(data)
	}
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	return image
}

// contentsOf is every row and every lost record. The site is not in it, because
// each start after a fault can give the copy another one.
func contentsOf(t *testing.T, s *Store) string {
	t.Helper()
	var all []string
	for _, c := range changes(t, s, 0) {
		size := 0
		for _, column := range c.Version.Columns {
			size += len(column.Value.Bytes)
		}
		all = append(all, fmt.Sprintf("%s %s %d, dead %t, sealed %t, %d bytes", c.Key.Table, c.Key.Values[0].Bytes, c.Key.Values[0].Integer, c.Version.Dead, c.Sealed, size))
	}
	if err := s.View(func(tx replica.Tx) error {
		_, _, err := tx.CheckLost(nil, 100, func(r replica.CheckedRecord) {
			all = append(all, fmt.Sprintf("lost %x, day %d, marker %t, damaged %t", r.Sum[:4], r.Day, r.Marker, r.Damaged))
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(all)
	return strings.Join(all, "\n")
}

// A disk that fails is no proof of damage, and neither is the end of the agent.
// A call that returns an error did nothing or everything. After the fault, the
// copy opens again and has no damage.
func TestAFaultAtEachPlace(t *testing.T) {
	t.Parallel()
	inUpdate := func(f func(*Store, replica.Tx) error) func(context.Context, *Store) error {
		return func(_ context.Context, s *Store) error {
			return s.Update(func(tx replica.Tx) error { return f(s, tx) })
		}
	}
	key := func(k string) replica.Key { return replica.Key{Table: "t", Values: []replica.Value{str(k)}} }
	reads := func(_ context.Context, s *Store) error {
		return s.View(func(tx replica.Tx) error {
			_, stateErr := tx.State()
			_, ownErr := tx.Own(5)
			_, _, rowErr := tx.Row(key("key40"))
			_, _, straysErr := tx.Strays(replica.Key{}, 1000, func(replica.Row) bool { return true })
			_, _, strayErr := tx.Stray(key("none"))
			_, daysErr := tx.LostDays()
			_, _, lostErr := tx.CheckLost(nil, 100, func(replica.CheckedRecord) {})
			return errors.Join(stateErr, ownErr, rowErr, straysErr, strayErr, daysErr, lostErr,
				tx.Changes(0, func(replica.Change) bool { return true }),
				tx.Sums(func(uint16, replica.Sum) {}),
				tx.Leaf(key("key40").Leaf(), func(replica.Listed) bool { return true }),
				tx.Lost(20000, func(replica.LostRecord) bool { return true }))
		})
	}
	wreck := failingWreck(t)
	for _, c := range []struct {
		name string
		// more runs after the last work of the agent. In a file that needs a
		// repair, the start itself changes the contents.
		more, schema string
		// call is nil when it is the start that fails.
		call func(context.Context, *Store) error
	}{
		{"a start with a newer schema", "", failingSchema + `; CREATE TABLE more (k TEXT NOT NULL PRIMARY KEY, y BLOB)`, nil},
		{"a start that repairs the counter", `UPDATE liken_state SET seq = 3`, failingSchema, nil},
		{"a start that repairs the recorded schema", `UPDATE liken_copy SET schema = 'none'`, "", nil},
		{"the reads", "", failingSchema, reads},
		{"a check", "", failingSchema, func(_ context.Context, s *Store) error { return s.Check() }},
		{"a checkpoint", "", failingSchema, func(_ context.Context, s *Store) error { _, err := s.Checkpoint(0); return err }},
		{"an empty log", "", failingSchema, func(_ context.Context, s *Store) error {
			_, err := s.EmptyLog(context.Background(), LogLimits{Wait: time.Second, MostWait: time.Second, MostSync: time.Minute})
			return err
		}},
		{"a newer schema", "", failingSchema, func(ctx context.Context, s *Store) error {
			schema, err := ReadSchema(ctx, failingSchema+`; CREATE TABLE more (k TEXT NOT NULL PRIMARY KEY, y BLOB DEFAULT x'00')`)
			if err != nil {
				return err
			}
			return s.Apply(ctx, schema)
		}},
		{"a merge", "", failingSchema, inUpdate(func(_ *Store, tx replica.Tx) error {
			dead := remote("key30", 1<<50)
			dead.Version.Dead, dead.Version.Columns = true, nil
			for _, row := range []replica.Row{remote("key20", 1<<50), remote("new", 1<<50), dead} {
				if err := tx.Put(row); err != nil {
					return err
				}
			}
			return nil
		})},
		{"a seal", "", failingSchema, inUpdate(func(_ *Store, tx replica.Tx) (err error) {
			state, err := tx.State()
			if err != nil {
				return err
			}
			var all []replica.Change
			if err := tx.Changes(0, func(c replica.Change) bool { all = append(all, c); return true }); err != nil {
				return err
			}
			for _, c := range all {
				if !c.Sealed {
					if err := tx.Seal(c.Key, c.Seq, c.Row.Sum()); err != nil {
						return err
					}
				}
			}
			state.SealedThrough = state.Seq
			return tx.SetState(state)
		})},
		{"the lost records", "", failingSchema, inUpdate(func(_ *Store, tx replica.Tx) error {
			if err := tx.AddLost(replica.LostRecord{Row: remote("third", 5), Day: 20001, Reason: replica.LostDamaged}); err != nil {
				return err
			}
			old := remote("gone", 5)
			if err := tx.MarkLost(replica.LostMarker{Sum: old.Sum(), Table: "t", Day: 20002, Through: 5}); err != nil {
				return err
			}
			if err := tx.DropDamagedLost(replica.Sum{}); err != nil {
				return err
			}
			return tx.DropLost(15000)
		})},
		{"a salvage", "", failingSchema, func(ctx context.Context, s *Store) error {
			found, err := Salvage(ctx, wreck, s)
			if found.Stopped {
				return errors.Join(err, context.Canceled)
			}
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			image := failingImage(t, c.more)
			o := Options{BootID: testBoot}
			if c.schema != "" {
				o.Schema = readSchema(t, c.schema)
			}
			// try does the call with one fault: of the disk, or of the context.
			try := func(ofDisk, ofContext fault) (d *disk, ctx *stopping, err error) {
				d, ctx = newDisk(t), &stopping{Context: t.Context()}
				for name, data := range image {
					d.files[name] = slices.Clone(data)
				}
				begin := func() {
					d.mu.Lock()
					ctx.mu.Lock()
					d.fault, ctx.fault = ofDisk, ofContext
					ctx.mu.Unlock()
					d.mu.Unlock()
				}
				if c.call == nil {
					begin()
				}
				s, err := open(ctx, o, diskFiles{d})
				if err != nil {
					return d, ctx, err
				}
				if c.call != nil {
					// The pages in memory would hide the disk.
					if err := errors.Join(s.reader.c.ReleaseMemory(), s.writer.c.ReleaseMemory()); err != nil {
						t.Fatal(err)
					}
					begin()
					err = c.call(ctx, s)
				}
				d.fault.places, ctx.fault.places = nil, nil
				s.Close()
				return d, ctx, err
			}
			after := func(d *disk) string {
				d.fault = fault{}
				s, err := open(t.Context(), Options{BootID: testBoot}, diskFiles{d})
				if err != nil {
					t.Fatalf("the copy does not open after the fault: %v", err)
				}
				defer s.Close()
				if err := s.Check(); err != nil {
					t.Error(err)
				}
				return contentsOf(t, s)
			}
			whole, ctx, err := try(fault{places: map[string]bool{}}, fault{places: map[string]bool{}})
			if err != nil {
				t.Fatal(err)
			}
			onDisk, onContext := whole.fault.first, ctx.fault.first
			done := after(whole)
			untouched, _, err := try(fault{at: 1, stays: true}, fault{})
			before := after(untouched)
			if err == nil {
				t.Fatal("the call did not notice that the whole disk fails")
			}
			failed := 0
			check := func(what string, d *disk, err error) {
				got := after(d)
				switch {
				case errors.Is(err, ErrDamaged):
					t.Errorf("%s counts as damage: %v", what, err)
				case err == nil && got != done:
					t.Errorf("%s gave no error, and the contents are\n%s\nand not\n%s", what, got, done)
				case err != nil && got != before && got != done:
					t.Errorf("half of the call is there after %s and %v:\n%s", what, err, got)
				case err != nil:
					failed++
				}
			}
			for i, at := range onDisk {
				for _, stays := range []bool{false, true} {
					if !*everyFault && stays != (i%2 == 0) {
						continue
					}
					d, _, err := try(fault{at: at, stays: stays}, fault{})
					check(fmt.Sprintf("a fault of the disk at %d, stays %t,", at, stays), d, err)
				}
			}
			for i, at := range onContext {
				if !*everyFault && i%2 != 0 {
					continue
				}
				d, _, err := try(fault{}, fault{at: at, stays: true})
				check(fmt.Sprintf("a stop at %d", at), d, err)
			}
			t.Logf("%d places with the disk, %d with the context, %d errors, changes %t", len(onDisk), len(onContext), failed, before != done)
		})
	}
}

// failingWreck is a directory for Salvage with a few rows of its own.
func failingWreck(t *testing.T) string {
	dir, aside := t.TempDir(), t.TempDir()
	s := openStore(t, dir, failingSchema)
	must(t, program(t, dir), `INSERT INTO t VALUES ('salvaged', 'x'), ('key1', 'y'); INSERT INTO w VALUES (1000, 'z')`)
	if err := s.Update(func(tx replica.Tx) error {
		return tx.AddLost(replica.LostRecord{Row: remote("salvaged", 5), Day: 20000, Reason: replica.LostToLaterEdit})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	for name, data := range maps.All(contents(t, dir)) {
		if name == FileName {
			if err := os.WriteFile(filepath.Join(aside, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return aside
}
