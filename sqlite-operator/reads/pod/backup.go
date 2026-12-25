package pod

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	// The library of the other files, ncruces/go-sqlite3, has no
	// sqlite_dbpage. Without it, no way of SQLite gives the pages of a
	// snapshot in their order: the backup API and VACUUM INTO write the first
	// page last, so they need a file as large as the database.
	_ "modernc.org/sqlite"

	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// backup writes the file as one read transaction sees it. The transaction
// holds a mark in the log, so no checkpoint puts a later page into the file,
// and the log becomes no shorter while it runs.
//
// This library follows a link in the place of the file, so the store looks at what
// the process has open before anything goes out.
func backup(ctx context.Context, dir string, seal func(context.Context) (bool, error), out io.Writer) error {
	held, err := store.Hold(dir)
	if err != nil {
		return notReady(err)
	}
	defer held.Close() // after the connection, whose locks it would drop
	uri := url.URL{Scheme: "file", Path: held.Name(), RawQuery: "mode=ro&_pragma=busy_timeout(10000)&_pragma=trusted_schema(0)&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return fmt.Errorf("opening the copy: %w", err)
	}
	defer db.Close()
	tx, unsealed, err := sealed(ctx, db, seal)
	if err != nil {
		return fmt.Errorf("opening the copy: %w", err)
	}
	defer tx.Rollback()
	var size, pages int64
	if err := tx.QueryRowContext(ctx, `SELECT page_size, page_count FROM pragma_page_size, pragma_page_count`).Scan(&size, &pages); err != nil {
		return fmt.Errorf("reading the size of the copy: %w", err)
	}
	if err := held.Verify(); err != nil {
		return fmt.Errorf("reading the copy: %w", err)
	}
	if err := send(out, reads.Line{Size: size * pages, Unsealed: unsealed}); err != nil {
		return err
	}
	sum := sha256.New()
	if err := eachPage(ctx, tx, pages, size, io.MultiWriter(out, sum)); err != nil {
		return err
	}
	return send(out, reads.Line{End: &reads.End{SHA256: hex.EncodeToString(sum.Sum(nil))}})
}

// sealed begins a transaction that sees no edit without a checksum. The copies on other
// nodes cannot tell such an edit from a damaged one after somebody restored the backup.
// A program can write between the answer of the agent and the transaction, so this tries
// again. A backup without these checksums is better than none, so there is an end, also
// when the agent is away.
func sealed(ctx context.Context, db *sql.DB, seal func(context.Context) (bool, error)) (tx *sql.Tx, unsealed int64, err error) {
	limited, cancel := context.WithTimeout(ctx, reads.SealFor)
	defer cancel()
	for {
		if tx, err = db.BeginTx(ctx, nil); err != nil {
			return nil, 0, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT seq - sealed_through FROM liken_state`).Scan(&unsealed); err != nil {
			return nil, 0, errors.Join(err, tx.Rollback())
		}
		if unsealed == 0 || limited.Err() != nil {
			return tx, unsealed, nil
		}
		if err := tx.Rollback(); err != nil {
			return nil, 0, err
		}
		if _, err := seal(limited); err != nil {
			cancel() // It answers no better the next time.
			continue
		}
		select {
		case <-limited.Done():
		case <-time.After(sealPause):
		}
	}
}

// sealPause gives a program that writes a moment for its next commit.
const sealPause = 10 * time.Millisecond

func eachPage(ctx context.Context, tx *sql.Tx, pages, size int64, out io.Writer) error {
	rows, err := tx.QueryContext(ctx, `SELECT pgno, data FROM sqlite_dbpage ORDER BY pgno`)
	if err != nil {
		return fmt.Errorf("reading the pages: %w", err)
	}
	defer rows.Close()
	next := int64(1)
	for ; rows.Next(); next++ {
		var number int64
		var page sql.RawBytes
		if err := rows.Scan(&number, &page); err != nil {
			return fmt.Errorf("reading page %d: %w", next, err)
		}
		if number != next || int64(len(page)) != size {
			return fmt.Errorf("SQLite gave page %d with %d bytes, want page %d with %d", number, len(page), next, size)
		}
		if number == 1 {
			page = withoutLog(page)
		}
		if _, err := out.Write(page); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading page %d: %w", next, err)
	}
	if next != pages+1 {
		return fmt.Errorf("SQLite gave %d pages, want %d", next-1, pages)
	}
	return nil
}

// withoutLog changes the two version numbers of the header from 2, which says
// that a write-ahead log belongs to the file, to 1. PRAGMA journal_mode =
// DELETE does the same. With a 2, SQLite cannot open the file in a directory
// that it cannot write.
func withoutLog(first []byte) []byte {
	page := append([]byte(nil), first...)
	page[18], page[19] = 1, 1
	return page
}
