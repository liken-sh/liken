package main

import (
	"context"
	"database/sql"
	"errors"
	"sync"
)

type follower struct {
	mu      sync.Mutex
	Rows    map[string]row
	Cursor  int64
	site    string
	changed chan struct{}
}

func (f *follower) advance(ctx context.Context, db *sql.DB, site string, seq int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if site != f.site || f.Rows == nil {
		f.Rows = map[string]row{}
		f.Cursor = 0
		f.site = site
	}
	if seq < f.Cursor {
		return errors.New("change counter moved backwards at the same site")
	}
	if err = scanRows(ctx, tx, "s.liken_seq>?", f.Cursor, f.Rows); err != nil {
		return err
	}
	// Coalesced notifications can skip counters. Advance only to the
	// advertised point, even if SQL already saw a later transaction.
	f.Cursor = seq
	if f.changed != nil {
		close(f.changed)
	}
	f.changed = make(chan struct{})
	return nil
}
