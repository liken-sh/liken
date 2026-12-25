package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// lostRows leaves out the records that a copy cannot read. When no copy can read
// one, the check reports its edit as unaccounted.
func lostRows(ctx context.Context, db *sql.DB) ([]row, error) {
	query := os.Getenv("LOST_SQL")
	if query == "" {
		query = "SELECT row FROM liken_lost WHERE reason <> 'LostUnreadable'"
	}
	rs, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("reading lost versions with LOST_SQL: %w", err)
	}
	defer rs.Close()
	var lost []row
	for rs.Next() {
		var b []byte
		if err = rs.Scan(&b); err != nil {
			return nil, err
		}
		v, tail, err := replica.DecodeRow(b)
		if err != nil || len(tail) > 0 {
			return nil, errors.New("invalid encoded lost row")
		}
		if v.Key.Table != "edits" {
			continue
		}
		if len(v.Key.Values) != 1 {
			return nil, errors.New("invalid lost key")
		}
		r := row{Key: string(v.Key.Values[0].Bytes), Site: v.Version.Site, N: v.Version.N, At: v.Version.At, Dead: v.Version.Dead}
		for _, c := range v.Version.Columns {
			switch c.Name {
			case "value":
				r.Value = string(c.Value.Bytes)
			case "extra":
				r.Extra = int(c.Value.Integer)
			}
		}
		lost = append(lost, r)
		if len(lost) > 100000 {
			return nil, errors.New("more than 100000 losses")
		}
	}
	return lost, rs.Err()
}
