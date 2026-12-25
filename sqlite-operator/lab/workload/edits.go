package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"
)

// Keep a single connection per handle so every statement has the same
// SQLite length limit. The writer has its own immediate transactions.
func openDatabase(writer bool) (*sql.DB, error) {
	dsn := "file:/data/database.sqlite?mode=rw&_pragma=busy_timeout(2500)"
	if writer {
		dsn += "&_txlock=immediate&_pragma=synchronous(FULL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	defer conn.Close()
	_, err = sqlite.Limit(conn, 0, maxLine) // SQLITE_LIMIT_LENGTH
	return db, err
}

func extra(ctx context.Context, tx *sql.Tx) (bool, error) {
	var added bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info('edits') WHERE name='extra')").Scan(&added)
	return added, err
}

func scanRows(ctx context.Context, tx *sql.Tx, where string, arg any, rows map[string]row) error {
	added, err := extra(ctx, tx)
	if err != nil {
		return err
	}
	column := "0"
	if added {
		column = "coalesce(e.extra,0)"
	}
	// A broken join must not hide a live row with no matching shadow.
	rs, err := tx.QueryContext(ctx, `SELECT s.id,s.liken_site,s.liken_n,s.liken_at,s.liken_dead,coalesce(e.value,''),`+column+`
 FROM liken_sync_edits s LEFT JOIN edits e USING(id) WHERE `+where, arg)
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.Key, &r.Site, &r.N, &r.At, &r.Dead, &r.Value, &r.Extra); err != nil {
			return err
		}
		rows[r.Key] = r
		if len(rows) > 100000 {
			return errors.New("more than 100000 rows")
		}
	}
	return rs.Err()
}

// Write intent before COMMIT. A power cut between COMMIT and the next
// HTTP request otherwise makes a legitimate row look invented.
func edit(ctx context.Context, db *sql.DB, key, value string, record func(entry) error) (entry, error) {
	var e entry
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	e.locked = time.Now()
	if err = tx.QueryRowContext(ctx, "SELECT seq FROM liken_state").Scan(&e.From); err != nil {
		return e, err
	}
	versions := map[string]row{}
	if err = scanRows(ctx, tx, "s.id=?", key, versions); err != nil {
		return e, err
	}
	e.Parent = versions[key]
	added, err := extra(ctx, tx)
	if err != nil {
		return e, err
	}
	switch {
	case value == "" && !e.Parent.Dead && e.Parent.Key != "":
		_, err = tx.ExecContext(ctx, "DELETE FROM edits WHERE id=?", key)
	case value == "":
		return e, sql.ErrNoRows
	case e.Parent.Key != "" && !e.Parent.Dead && added:
		_, err = tx.ExecContext(ctx, "UPDATE edits SET value=?,extra=1 WHERE id=?", value, key)
	case e.Parent.Key != "" && !e.Parent.Dead:
		_, err = tx.ExecContext(ctx, "UPDATE edits SET value=? WHERE id=?", value, key)
	case added:
		_, err = tx.ExecContext(ctx, "INSERT INTO edits(id,value,extra) VALUES(?,?,1)", key, value)
	default:
		_, err = tx.ExecContext(ctx, "INSERT INTO edits(id,value) VALUES(?,?)", key, value)
	}
	if err != nil {
		return e, err
	}
	if err = scanRows(ctx, tx, "s.id=?", key, versions); err != nil {
		return e, err
	}
	e.Row = versions[key]
	// Never let an unexpected trigger authorize its own bad value.
	wantExtra := 0
	if added && value != "" {
		wantExtra = 1
	}
	if e.Row.Value != value || e.Row.Dead != (value == "") || e.Row.Extra != wantExtra {
		return e, fmt.Errorf("edit %q did not store the supplied contents", key)
	}
	var through int64
	if err = tx.QueryRowContext(ctx, "SELECT seq FROM liken_state").Scan(&through); err != nil {
		return e, err
	}
	if e.Row.N != through || through != e.From+1 {
		return e, fmt.Errorf("edit %q advanced %d to %d with stamp %d", key, e.From, through, e.Row.N)
	}
	e.Kind = "intent"
	if err = record(e); err != nil {
		return e, err
	}
	if err = tx.Commit(); err != nil {
		return e, err
	}
	e.Kind = "commit"
	return e, record(e)
}
