package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func lostEdit(n int64) replica.LostRecord {
	return replica.LostRecord{Day: today(), Reason: replica.LostToLaterEdit, Row: replica.Row{
		Key:     replica.Key{Table: "t", Values: []replica.Value{str(fmt.Sprint("lost ", n))}},
		Version: replica.Version{Stamp: replica.Stamp{At: 1, Site: 2, N: n}, From: n, Columns: []replica.Column{{Name: "a", Value: str("x")}}},
	}}
}

func markLost(t *testing.T, s *Store, m replica.LostMarker) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) error { return tx.MarkLost(m) }); err != nil {
		t.Fatal(err)
	}
}

func checkLost(t *testing.T, s *Store) (all []replica.CheckedRecord) {
	t.Helper()
	if err := s.View(func(tx replica.Tx) error {
		_, _, err := tx.CheckLost(nil, 1000, func(r replica.CheckedRecord) { all = append(all, r) })
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

func marked(m replica.LostMarker) replica.CheckedRecord {
	return replica.CheckedRecord{Sum: m.Sum, Day: m.Day, Table: m.Table, Marker: true, Through: m.Through}
}

func wantLost(t *testing.T, s *Store, want ...replica.CheckedRecord) {
	t.Helper()
	if got := checkLost(t, s); fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Errorf("got the records\n%+v\nwant\n%+v", got, want)
	}
}

func TestAMarkerTakesThePlaceOfARecord(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, table := range []string{"t", "", "gone", "it's \"\xff\x00\" <b>"} {
		t.Run(fmt.Sprintf("%q", table), func(t *testing.T) {
			dir := t.TempDir()
			s := openToClose(t, dir, small)
			r := lostEdit(1)
			lose(t, s, r.Row)
			m := replica.LostMarker{Sum: r.Row.Sum(), Table: table, Day: 20_000, Through: 1<<62 + 1}
			markLost(t, s, m)
			wantLost(t, s, marked(m))
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = openStore(t, dir, small)
			wantLost(t, s, marked(m))
			if err := s.View(func(tx replica.Tx) error {
				return tx.Lost(m.Day, func(replica.LostRecord) bool { t.Error("Lost gave the marker"); return true })
			}); err != nil {
				t.Fatal(err)
			}
			// Nothing here can look like an edit that a program could trust.
			const read = `SELECT count(*) FROM liken_lost WHERE reason = 'LostUnreadable' AND day = 20000 AND at = 20000 * 86400000
				AND json_array_length(key) = 0 AND contents = '{}' AND site = 0 AND n = 0 AND dead = 0`
			if n := count(t, program(t, dir), read); n != 1 {
				t.Error("a program reads something else")
			}

			// A peer sends the record.
			if err := s.Update(func(tx replica.Tx) error { return tx.AddLost(r) }); err != nil {
				t.Fatal(err)
			}
			wantLost(t, s, replica.CheckedRecord{Sum: m.Sum, Day: r.Day, Table: "t", Whole: true, Record: r})
		})
	}
}

func TestAMarkerGoesWithItsDay(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := openStore(t, t.TempDir(), small)
	older, newer := replica.LostMarker{Sum: replica.Sum{1}, Day: 10}, replica.LostMarker{Sum: replica.Sum{2}, Day: 11}
	markLost(t, s, older)
	markLost(t, s, newer)
	if err := s.Update(func(tx replica.Tx) error { return tx.DropLost(11) }); err != nil {
		t.Fatal(err)
	}
	wantLost(t, s, marked(newer))
}

// Each column of a marker, damaged. A scrub writes a marker again, and the next
// one has nothing to do. The copy knows of the loss all the time, also after a
// restart.
func TestADamagedMarkerIsReplaced(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, damage := range []string{
		`row = zeroblob(length(row))`, `row = x''`, `row = CAST(substr(row, 1, length(row) - 1) || x'ff' AS BLOB)`,
		`row = CAST(substr(row, 1, 47) || x'55' || substr(row, 49) AS BLOB)`, // Through, which is nowhere else
		`day = day - 1`, `day = 'x'`, `reason = 'LostToLaterEdit'`, `reason = ''`, `table_name = 'u'`, `key = '["one"]'`,
		`dead = 1`, `contents = '{"a":1}'`, `at = 5`, `site = 1`, `n = 1`,
		`sum = CAST(x'00' || substr(sum, 2) AS BLOB)`, `sum = x'01'`, `sum = 7`,
	} {
		for _, when := range []string{"while the agent runs", "before a start"} {
			t.Run(damage+", "+when, func(t *testing.T) {
				p := newPair(t, "a") // No peer has the record.
				lose(t, p.n["a"].store, lostEdit(1).Row)
				p.damage("a", `UPDATE liken_lost SET row = zeroblob(length(row))`)
				p.must(p.restart("a", "boot"))
				p.round()
				markers := func() int64 {
					return count(t, p.n["a"].program, `SELECT count(*) FROM liken_lost WHERE reason = 'LostUnreadable'`)
				}
				if n := markers(); n != 1 {
					t.Fatalf("the scrub left %d markers, want 1", n)
				}

				state, err := p.n["a"].store.state()
				if err != nil {
					t.Fatal(err)
				}
				p.damage("a", `UPDATE liken_lost SET `+damage)
				if when == "before a start" {
					p.must(p.restart("a", "boot"))
				}
				p.round()
				if n := markers(); n != 1 {
					t.Errorf("after the damage there are %d markers, want 1", n)
				}
				for _, r := range checkLost(t, p.n["a"].store) {
					if !r.Marker || r.Through > state.Seq || r.Day != today() && r.Day != p.now/86_400_000 {
						t.Errorf("the scrub left the record %+v, and the counter is %d", r, state.Seq)
					}
				}
				before := p.lost("a")
				p.round()
				if after := p.lost("a"); after != before {
					t.Errorf("another scrub changed\n%s to\n%s", before, after)
				}
				p.must(p.restart("a", "boot"))
				if n := p.n["a"].copy.LostRecords(); n != 1 {
					t.Errorf("after a restart the copy knows of %d losses, want 1", n)
				}
			})
		}
	}
}

// The drop of the record and the marker are one transaction, so no cut leaves
// neither, and after a sync the marker stays.
func TestAMarkerSurvivesAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	d := newDisk(t)
	schema := readSchema(t, small)
	s, err := open(t.Context(), Options{Schema: schema, BootID: testBoot}, diskFiles{d})
	if err != nil {
		t.Fatal(err)
	}
	r := lostEdit(1)
	lose(t, s, r.Row)
	if err := s.Sync(); err != nil {
		t.Fatal(err)
	}
	start := len(d.log)
	m := replica.LostMarker{Sum: r.Row.Sum(), Table: "t", Day: today(), Through: 3}
	if err := s.Update(func(tx replica.Tx) error { return errors.Join(tx.DropDamagedLost(m.Sum), tx.MarkLost(m)) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(); err != nil {
		t.Fatal(err)
	}
	synced := len(d.log)
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewPCG(*cutSeed, 3))
	for step := start; step <= len(d.log); step++ {
		image := d.cut(t, step, random)
		after, err := open(t.Context(), Options{Schema: schema, BootID: "boot-2"}, diskFiles{image})
		if err != nil {
			t.Fatalf("a cut at step %d: %v", step, err)
		}
		got := checkLost(t, after)
		if len(got) != 1 || !got[0].Marker && (!got[0].Whole || step >= synced) {
			t.Errorf("a cut at step %d of %d to %d left %+v", step, start, synced, got)
		}
		after.Close()
		vfs.Unregister(image.name)
	}
}

func TestSalvageKeepsTheMarkOfALoss(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, small)
	whole, unreadable, unnamed, here := lostEdit(1), lostEdit(2), lostEdit(3), lostEdit(4)
	for _, r := range []replica.LostRecord{whole, unreadable, unnamed} {
		lose(t, s, r.Row)
	}
	marker := replica.LostMarker{Sum: replica.Sum{9}, Table: "gone", Day: today() - 7, Through: 99}
	markLost(t, s, marker)
	known := replica.LostMarker{Sum: here.Row.Sum(), Table: "t", Day: today() - 7}
	markLost(t, s, known)
	sum := func(r replica.LostRecord) []byte { sum := r.Row.Sum(); return sum[:] }
	for _, damage := range []struct {
		sql string
		sum []byte
	}{
		{`UPDATE liken_lost SET row = zeroblob(length(row)) WHERE sum = ?`, sum(unreadable)},
		{`UPDATE liken_lost SET sum = 7 WHERE sum = ?`, sum(unnamed)},
	} {
		if err := s.writer.exec(damage.sql, damage.sum); err != nil {
			t.Fatal(err)
		}
	}
	into := openStore(t, t.TempDir(), small)
	lose(t, into, here.Row)
	want := map[replica.Sum]replica.CheckedRecord{
		whole.Row.Sum():      {Sum: whole.Row.Sum(), Day: today(), Table: "t", Whole: true, Record: whole},
		here.Row.Sum():       {Sum: here.Row.Sum(), Day: today(), Table: "t", Whole: true, Record: here},
		unreadable.Row.Sum(): marked(replica.LostMarker{Sum: unreadable.Row.Sum(), Table: "t", Day: today()}),
		{}:                   marked(replica.LostMarker{Table: "t", Day: today()}), // Its checksum is gone, so nothing proves it.
		marker.Sum:           marked(replica.LostMarker{Sum: marker.Sum, Table: marker.Table, Day: marker.Day}),
	}
	for range 2 { // It can run again.
		found, err := Salvage(t.Context(), dir, into)
		if err != nil || found.Lost != 1 {
			t.Errorf("got %+v and the error %v", found, err)
		}
	}
	got := checkLost(t, into)
	for _, r := range got {
		if fmt.Sprintf("%+v", r) != fmt.Sprintf("%+v", want[r.Sum]) {
			t.Errorf("got the record\n%+v\nwant\n%+v", r, want[r.Sum])
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d records, want %d", len(got), len(want))
	}
}

// With a schema that is a guess, SQLite could read a page of another table as
// liken_lost, and each row there would become a loss.
func TestSalvageMarksNothingFromAnotherTable(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const schema = `CREATE TABLE a (k TEXT NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (k, n)) WITHOUT ROWID;
		CREATE TABLE b (k INTEGER NOT NULL PRIMARY KEY, a TEXT) WITHOUT ROWID`
	guessed := 0
	for rows := 10; rows <= 1000; rows *= 3 {
		dir := t.TempDir()
		s := openStore(t, dir, schema)
		p := program(t, dir)
		numbers := fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) `, rows)
		must(t, p, numbers+`INSERT INTO a SELECT hex(randomblob(20)), i FROM n; `+numbers+`INSERT INTO b SELECT i, 'x' FROM n; VACUUM`)
		if _, err := s.Checkpoint(0); err != nil {
			t.Fatal(err)
		}
		// This starts the log again, without the first page.
		must(t, p, `UPDATE b SET a = 'y' WHERE k = 1`)
		breakFile(t, dir, 0, testPage)
		into := openStore(t, t.TempDir(), schema)
		found, err := Salvage(t.Context(), dir, into)
		if err != nil {
			t.Fatal(err)
		}
		if found.GuessedSchema {
			guessed++
		}
		wantLost(t, into)
	}
	if guessed == 0 {
		t.Error("no schema was a guess")
	}
}

// Every checksum of another length reads as the zero one, so all those records
// become one marker, in whatever page each of them is.
func TestRecordsWithChecksumsOfAnotherLengthBecomeOneMarker(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a")
	for n := range int64(6) {
		lose(t, p.n["a"].store, lostEdit(n+1).Row)
	}
	p.must(p.restart("a", "boot"))
	p.damage("a", `UPDATE liken_lost SET sum = 7 WHERE sum = (SELECT min(sum) FROM liken_lost)`)
	p.damage("a", `UPDATE liken_lost SET sum = CAST(sum || x'ff' AS BLOB) WHERE sum = (SELECT max(sum) FROM liken_lost)`)
	p.must(p.restart("a", "boot"))
	scrub := func(when string) {
		t.Helper()
		for range 20 { // pages of one record
			out, _, err := p.n["a"].copy.Scrub(p.now, 1)
			p.take("a")(out, err)
		}
		if n := count(t, p.n["a"].program, `SELECT count(*) FROM liken_lost WHERE reason = 'LostUnreadable' AND sum = zeroblob(16)`); n != 1 {
			t.Errorf("%s there are %d markers, want 1", when, n)
		}
		if n := count(t, p.n["a"].program, `SELECT count(*) FROM liken_lost WHERE typeof(sum) <> 'blob' OR length(sum) <> 16`); n != 0 {
			t.Errorf("%s there are %d records with a checksum of another length", when, n)
		}
		if n := p.n["a"].copy.LostRecords(); n != 5 {
			t.Errorf("%s the copy knows of %d losses, want 4 and 1 for the two", when, n)
		}
	}
	scrub("after a scrub")
	before := p.lost("a")
	p.must(p.restart("a", "boot"))
	scrub("after a restart")
	if after := p.lost("a"); after != before {
		t.Errorf("the restart and its scrub changed\n%s to\n%s", before, after)
	}
}

func TestAMarkerWithTheZeroChecksumReplacesEachOfAnotherLength(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	s := openStore(t, t.TempDir(), small)
	for n := range int64(3) {
		lose(t, s, lostEdit(n+1).Row)
	}
	if err := s.writer.exec(`UPDATE liken_lost SET sum = CAST(substr(sum, 1, 15) AS BLOB) WHERE sum > (SELECT min(sum) FROM liken_lost)`); err != nil {
		t.Fatal(err)
	}
	markLost(t, s, replica.LostMarker{Day: 5})
	got := checkLost(t, s)
	if len(got) != 2 || !got[0].Marker || !got[1].Whole {
		t.Errorf("got the records %+v, want the marker and the whole one", got)
	}
}

// Through is 0 in a marker that a salvage writes, so no answer about an edit of
// the present site counts it. That is right only because the copy gets a new
// site, in the same boot too: a program that asks after an earlier edit hears
// that the site changed. With the old site, nobody would hear of the loss.
func TestASalvageWithAMarkerChangesTheSite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir, aside := t.TempDir(), t.TempDir()
	s := openToClose(t, dir, small)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('one', 'x')`)
	marker, unreadable := replica.LostMarker{Sum: replica.Sum{9}, Table: "t", Day: today(), Through: 1}, lostEdit(1)
	markLost(t, s, marker)
	lose(t, s, unreadable.Row)
	must(t, p, `UPDATE liken_lost SET row = zeroblob(length(row)) WHERE reason = 'LostToLaterEdit'`)
	old, err := s.state()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Checkpoint(0); err != nil {
		t.Fatal(err)
	}
	must(t, p, `UPDATE t SET a = 'y'`) // It starts the log again, without the first page.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	breakFile(t, dir, 0, testPage)
	if _, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot}); !errors.Is(err, ErrDamaged) {
		t.Fatalf("opening the damaged file gave the error %v", err)
	}
	if err := setAside(t.Context(), dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(Refill(t.Context(), dir, testBoot, openStore(t, t.TempDir(), small), nil)); err != nil {
		t.Fatal(err)
	}
	again, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if found, err := Salvage(t.Context(), aside, again); err != nil || found.LostUnreadable != 2 {
		t.Fatalf("got %+v and the error %v", found, err)
	}
	markers := 0
	for _, r := range checkLost(t, again) {
		if r.Marker && r.Through == 0 {
			markers++
		}
	}
	state, err := again.state()
	if err != nil {
		t.Fatal(err)
	}
	if markers != 2 || state.Site == old.Site {
		t.Errorf("the copy has %d markers with Through 0, want 2. Its site was %d and is %d", markers, old.Site, state.Site)
	}

	must(t, p, `INSERT INTO t VALUES ('two', 'x')`)
	c, err := replica.Open(again, 1, replica.Config{Copies: 1, Durable: true, Registered: true})
	if err != nil {
		t.Fatal(err)
	}
	now := today() * 86_400_000
	answer := func(site, from, through int64) replica.Answer {
		t.Helper()
		out, err := c.Wait(now, 1, site, from, through)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; len(out.Answers) == 0 && i < 5; i++ {
			now += 1000
			if out, err = c.Tick(now); err != nil {
				t.Fatal(err)
			}
		}
		if len(out.Answers) != 1 {
			t.Fatalf("got the answers %+v, want one", out.Answers)
		}
		return replica.Answer(out.Answers[0])
	}
	if got := answer(old.Site, 0, 1); !errors.Is(got.Err, replica.ErrSiteChanged) {
		t.Errorf("about an edit from before the damage, got %+v, want ErrSiteChanged", got)
	}
	if state, err = again.state(); err != nil {
		t.Fatal(err)
	}
	if got := answer(state.Site, state.Seq-1, state.Seq); got.Err != nil || got.Unnamed != 0 {
		t.Errorf("about an edit of the new site, got %+v, want one with no loss", got)
	}
}
