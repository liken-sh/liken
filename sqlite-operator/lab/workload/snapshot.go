package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"time"
)

func (f *follower) snapshot(ctx context.Context, db *sql.DB) (snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := snapshot{Rows: map[string]row{}, Followed: maps.Clone(f.Rows), Cursor: f.Cursor}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT seq FROM liken_state").Scan(&s.Seq); err != nil {
		return s, err
	}
	if err = scanRows(ctx, tx, "s.liken_seq>?", -1, s.Rows); err != nil {
		return s, err
	}
	// Include live rows without a shadow so the authorship check sees
	// them even when no trigger ran.
	rs, err := tx.QueryContext(ctx, "SELECT id,value FROM edits WHERE id NOT IN (SELECT id FROM liken_sync_edits)")
	if err != nil {
		return s, err
	}
	defer rs.Close()
	for rs.Next() {
		var r row
		if err = rs.Scan(&r.Key, &r.Value); err != nil {
			return s, err
		}
		s.Rows[r.Key] = r
		if len(s.Rows) > 100000 {
			return s, errors.New("too many rows")
		}
	}
	return s, rs.Err()
}

func complete(rows map[string]row, n int) bool {
	for i := 1; i <= n; i++ {
		if rows[fmt.Sprintf("end-%d", i)].Key == "" {
			return false
		}
	}
	return true
}

func (f *follower) dump(ctx context.Context, db *sql.DB, n int) (snapshot, error) {
	// A marker is written on each surviving node after all writers
	// stop. Wait for changed, never ask SQL repeatedly on a timer.
	deadline, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	for {
		f.mu.Lock()
		wake := f.changed
		f.mu.Unlock()
		s, err := f.snapshot(ctx, db)
		if err != nil {
			return s, err
		}
		if complete(s.Rows, n) && s.Cursor == s.Seq || deadline.Err() != nil {
			s.Lost, err = lostRows(ctx, db)
			return s, err
		}
		select {
		case <-wake:
		case <-deadline.Done():
		}
	}
}
