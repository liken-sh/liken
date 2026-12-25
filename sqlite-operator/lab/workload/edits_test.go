package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	_ "modernc.org/sqlite"
)

func fixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	must(t, err)
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
 CREATE TABLE edits(id TEXT PRIMARY KEY, value TEXT NOT NULL);
 CREATE TABLE liken_state(site INTEGER,seq INTEGER);
 INSERT INTO liken_state VALUES(7,0);
 CREATE TABLE liken_sync_edits(id TEXT PRIMARY KEY,liken_seq INTEGER,liken_site INTEGER,liken_n INTEGER,liken_at INTEGER,liken_dead INTEGER);
 CREATE TABLE liken_lost(row BLOB, reason TEXT);`)
	must(t, err)
	for _, op := range []struct{ event, ref, dead string }{{"INSERT", "NEW", "0"}, {"UPDATE", "NEW", "0"}, {"DELETE", "OLD", "1"}} {
		_, err = db.Exec("CREATE TRIGGER stamp" + op.event + " AFTER " + op.event + " ON edits BEGIN UPDATE liken_state SET seq=seq+1; INSERT OR REPLACE INTO liken_sync_edits SELECT " + op.ref + ".id,seq,site,seq,seq," + op.dead + " FROM liken_state; END")
		must(t, err)
	}
	return db
}

func editForTest(t *testing.T, ctx context.Context, db *sql.DB, key, value string) entry {
	t.Helper()
	e, err := edit(ctx, db, key, value, func(entry) error { return nil })
	must(t, err)
	return e
}

func TestEditsAndFollower(t *testing.T) {
	db := fixture(t)
	ctx := t.Context()
	a := editForTest(t, ctx, db, "1", "a")
	b := editForTest(t, ctx, db, "1", "b")
	var f follower
	must(t, f.advance(ctx, db, "7", 2))
	if b.Parent != a.Row || b.From != 1 || f.Rows["1"] != b.Row {
		t.Fatal(b, f.Rows)
	}
	c := editForTest(t, ctx, db, "1", "")
	must(t, f.advance(ctx, db, "7", 3))
	if !c.Row.Dead || f.Rows["1"] != c.Row || c.Parent != b.Row {
		t.Fatal(c, f.Rows)
	}
	_, err := db.Exec("DELETE FROM liken_sync_edits;UPDATE liken_state SET seq=0,site=8")
	must(t, err)
	must(t, f.advance(ctx, db, "8", 0))
	if len(f.Rows) != 0 || f.Cursor != 0 {
		t.Fatal(f.Rows)
	}
}

func TestLostRecord(t *testing.T) {
	db := fixture(t)
	v := replica.Row{Key: replica.Key{Table: "edits", Values: []replica.Value{{Type: replica.Text, Bytes: []byte("1")}}}, Version: replica.Version{Stamp: replica.Stamp{Site: 7, N: 2}, Dead: true}}
	_, err := db.Exec("INSERT INTO liken_lost VALUES (?, 'LostToLaterEdit'), (x'00ff', 'LostUnreadable')", v.Append(nil))
	must(t, err)
	got, err := lostRows(t.Context(), db)
	must(t, err)
	if len(got) != 1 || got[0] != (row{Key: "1", Site: 7, N: 2, Dead: true}) {
		t.Fatal(got)
	}
}

func TestSnapshotIncludesUnstampedRow(t *testing.T) {
	db := fixture(t)
	ctx := t.Context()
	var f follower
	must(t, f.advance(ctx, db, "7", 0))
	_, err := db.Exec("DROP TRIGGER stampINSERT; INSERT INTO edits VALUES ('orphan','x')")
	must(t, err)
	s, err := f.snapshot(ctx, db)
	must(t, err)
	if s.Rows["orphan"].Value != "x" {
		t.Fatal(s)
	}
}
func TestSchemaDuringWrites(t *testing.T) {
	db := fixture(t)
	ctx := t.Context()
	editForTest(t, ctx, db, "2", "before")
	_, err := db.Exec("ALTER TABLE edits ADD COLUMN extra INTEGER NOT NULL DEFAULT 0")
	must(t, err)
	after := editForTest(t, ctx, db, "2", "after")
	if after.Row.Extra != 1 || after.Parent.Extra != 0 {
		t.Fatal(after)
	}
}

func TestBarrierNeedsEveryWriter(t *testing.T) {
	for _, c := range []struct {
		keys []string
		want bool
	}{{[]string{"end-1", "end-2"}, true}, {[]string{"end-1"}, false}, {[]string{"end-1", "edit"}, false}} {
		t.Run(strings.Join(c.keys, "-"), func(t *testing.T) {
			values := map[string]row{}
			for _, k := range c.keys {
				values[k] = row{Key: k}
			}
			if complete(values, 2) != c.want {
				t.Fatal(values)
			}
		})
	}
}

func TestFailedAccountPreventsCommit(t *testing.T) {
	db := fixture(t)
	_, err := edit(t.Context(), db, "2", "value", func(entry) error { return io.ErrClosedPipe })
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	var seq int
	must(t, db.QueryRow("SELECT seq FROM liken_state").Scan(&seq))
	if seq != 0 {
		t.Fatal(seq)
	}
}

func TestTriggerCannotChangeTheAccountedValue(t *testing.T) {
	db := fixture(t)
	_, err := db.Exec("DROP TRIGGER stampINSERT; CREATE TRIGGER change_value AFTER INSERT ON edits BEGIN UPDATE edits SET value='other' WHERE id=NEW.id; END")
	must(t, err)
	_, err = edit(t.Context(), db, "2", "written", func(entry) error { return nil })
	if err == nil {
		t.Fatal("accepted a value the writer never sent")
	}
}
