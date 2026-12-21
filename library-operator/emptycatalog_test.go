package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"
	"testing/synctest"

	_ "modernc.org/sqlite"
)

// catalogSchemaPath is the schema every agent loads, from the image and
// from the local harness. The tests read the same file.
const catalogSchemaPath = "corrosion/schema/catalog.sql"

// The agent's extension creates these tables for versions, gaps and
// cluster members, so the shipped schema leaves them out.
const crsqlBookkeeping = `
CREATE TABLE crsql_db_versions (site_id BLOB NOT NULL PRIMARY KEY, db_version INTEGER NOT NULL);
CREATE TABLE __corro_bookkeeping_gaps (actor_id BLOB NOT NULL, start INTEGER NOT NULL, "end" INTEGER NOT NULL);
CREATE TABLE __corro_members (actor_id BLOB PRIMARY KEY NOT NULL, address TEXT NOT NULL, foca_state JSON);
CREATE TABLE __corro_seq_bookkeeping (site_id BLOB NOT NULL, db_version INTEGER NOT NULL, start_seq INTEGER NOT NULL,
	end_seq INTEGER NOT NULL, last_seq INTEGER NOT NULL, ts TEXT NOT NULL, PRIMARY KEY (site_id, db_version, start_seq));
`

// The SQLite driver exposes these methods on the connection behind sql.Conn.Raw.
type catalogSnapshot interface {
	Serialize() ([]byte, error)
	Deserialize([]byte) error
}

// Keep only the bytes. The first test can run inside synctest, where
// every goroutine that sql.Open starts must also finish.
var emptyCatalog = sync.OnceValues(func() ([]byte, error) {
	schema, err := os.ReadFile(catalogSchemaPath)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, string(schema)); err != nil {
		return nil, fmt.Errorf("loading the schema: %w", err)
	}
	if _, err := conn.ExecContext(ctx, crsqlBookkeeping); err != nil {
		return nil, fmt.Errorf("loading the cr-sqlite bookkeeping: %w", err)
	}
	var snapshot []byte
	err = conn.Raw(func(driver any) error {
		var err error
		snapshot, err = driver.(catalogSnapshot).Serialize()
		return err
	})
	return snapshot, err
})

func openEmptyCatalog(t *testing.T) *sql.DB {
	t.Helper()
	snapshot, err := emptyCatalog()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// The restored database belongs to this connection. Deserialize
	// copies the bytes into SQLite's own writable memory.
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Raw(func(driver any) error {
		return driver.(catalogSnapshot).Deserialize(snapshot)
	}); err != nil {
		t.Fatalf("restoring the empty catalog: %v", err)
	}
	return db
}

func TestEachSQLiteCatalogStartsEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const insert = "INSERT INTO movies (library, id) VALUES ('media/films', 'movie:tmdb:1001')"
		_, first := newSQLiteCatalog(t)
		if _, err := first.db.Exec(insert); err != nil {
			t.Fatal(err)
		}

		_, second := newSQLiteCatalog(t)
		if got := second.rowCount(t, "movies"); got != 0 {
			t.Fatalf("movie count in the second catalog = %d, want 0", got)
		}
		if got := first.rowCount(t, "movies"); got != 1 {
			t.Fatalf("opening a second catalog left %d movies in the first, want 1", got)
		}
		if _, err := second.db.Exec(insert); err != nil {
			t.Fatalf("writing the same movie to the second catalog: %v", err)
		}
		if got := first.rowCount(t, "movies"); got != 1 {
			t.Errorf("the first catalog holds %d movies, want 1", got)
		}
	})
}
