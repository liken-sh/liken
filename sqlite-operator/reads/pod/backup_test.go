package pod

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

// moments has rows that all have the number of the last transaction.
const moments = `CREATE TABLE moment(id INTEGER PRIMARY KEY, n INTEGER NOT NULL, padding BLOB NOT NULL);
	CREATE INDEX by_n ON moment(n);
	WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i LIMIT 1000)
	INSERT INTO moment SELECT i, 0, randomblob(2000) FROM i;`

// busy commits a transaction and tries a checkpoint before it takes the first
// line of the answer, and then every 128 KiB.
type busy struct {
	t       *testing.T
	program *sqlite3.Conn
	commits int
	next    int
	bytes.Buffer
}

func (b *busy) commit() {
	b.commits++
	check(b.t, b.program.Exec(fmt.Sprintf(`BEGIN IMMEDIATE; UPDATE moment SET n = %d, padding = randomblob(2000 + %d);
		INSERT INTO moment SELECT max(id) + 1, max(n), randomblob(9000) FROM moment; COMMIT`, b.commits, b.commits%300)))
	b.program.WALCheckpoint("main", sqlite3.CHECKPOINT_PASSIVE)
}

func (b *busy) Write(part []byte) (int, error) {
	if b.Len() >= b.next {
		b.commit()
		b.next = b.Len() + 128<<10
	}
	return b.Buffer.Write(part)
}

// one gives the first value of a statement.
func one(t *testing.T, c *sqlite3.Conn, sql string) string {
	t.Helper()
	stmt, _, err := c.Prepare(sql)
	check(t, err)
	defer stmt.Close()
	stmt.Step()
	check(t, stmt.Err())
	return stmt.ColumnText(0)
}

// unpack gives the file of an answer, and checks what the plugin checks too.
func unpack(t *testing.T, answer []byte) []byte {
	t.Helper()
	var first, last reads.Line
	line, rest, _ := bytes.Cut(answer, []byte("\n"))
	check(t, json.Unmarshal(line, &first))
	file := rest[:first.Size]
	check(t, json.Unmarshal(rest[first.Size:], &last))
	sum := sha256.Sum256(file)
	if last.End == nil || last.End.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("the end is %+v", last.End)
	}
	return file
}

func TestABackupIsOneMoment(t *testing.T) {
	for _, pageSize := range []int{512, 4096, 65536} {
		t.Run(fmt.Sprint(pageSize), func(t *testing.T) {
			dir := t.TempDir()
			b := &busy{t: t, program: aCopy(t, dir, "PRAGMA user_version = 3")}
			// The page size changes only with a VACUUM and without a log.
			check(t, b.program.Exec(fmt.Sprintf(`PRAGMA journal_mode = DELETE; PRAGMA page_size = %d; VACUUM; PRAGMA journal_mode = WAL;`, pageSize)+moments))
			b.commit()
			b.commit()
			check(t, backup(t.Context(), dir, nil, b))
			if b.commits < 10 {
				t.Fatalf("only %d transactions ran", b.commits)
			}

			// A directory that nobody can write, as a volume with backups can be.
			alone := t.TempDir()
			name := filepath.Join(alone, "backup.sqlite")
			check(t, os.WriteFile(name, unpack(t, b.Bytes()), 0o400))
			check(t, os.Chmod(alone, 0o500))
			t.Cleanup(func() { os.Chmod(alone, 0o700) })
			c, err := sqlite3.OpenFlags(name, sqlite3.OPEN_READONLY)
			check(t, err)
			defer c.Close()
			for _, tc := range []struct{ sql, want string }{
				{"PRAGMA integrity_check", "ok"},
				{"PRAGMA page_size", fmt.Sprint(pageSize)},
				{"PRAGMA journal_mode", "delete"},
				{"PRAGMA user_version", "3"},
				{"SELECT count(DISTINCT n) || ' ' || min(n) || ' ' || count(*) FROM moment", "1 2 1002"},
			} {
				if got := one(t, c, tc.sql); got != tc.want {
					t.Errorf("%s gives %q, want %q", tc.sql, got, tc.want)
				}
			}
			if left, err := os.ReadDir(alone); err != nil || len(left) != 1 {
				t.Errorf("next to the backup are %v, %v", left, err)
			}
		})
	}
}

// TestTheChecksumsOfABackup has a program that commits, and an agent that seals.
func TestTheChecksumsOfABackup(t *testing.T) {
	const edit, seal = `UPDATE liken_state SET seq = seq + 1`, `UPDATE liken_state SET sealed_through = seq`
	for _, tc := range []struct {
		name  string
		seals func(ctx context.Context, asked int, run func(sql string)) (bool, error)
		want  int64
		takes time.Duration
	}{
		{"the agent seals at once", func(_ context.Context, _ int, run func(string)) (bool, error) { run(seal); return true, nil }, 0, sealPause},
		{"a program commits after the first two answers", func(_ context.Context, asked int, run func(string)) (bool, error) {
			run(seal)
			if asked <= 2 {
				run(edit)
			}
			return true, nil
		}, 0, 3 * sealPause},
		{"a program holds the lock", func(context.Context, int, func(string)) (bool, error) { return false, nil }, 1, reads.SealFor},
		{"the agent is away", func(ctx context.Context, _ int, _ func(string)) (bool, error) { <-ctx.Done(); return false, ctx.Err() }, 1, reads.SealFor},
		{"the agent refuses", func(context.Context, int, func(string)) (bool, error) { return false, errors.New("no") }, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			program := aCopy(t, dir, edit)
			synctest.Test(t, func(t *testing.T) {
				asked, start := 0, time.Now()
				var out bytes.Buffer
				check(t, backup(t.Context(), dir, func(ctx context.Context) (bool, error) {
					asked++
					return tc.seals(ctx, asked, func(sql string) { check(t, program.Exec(sql)) })
				}, &out))
				var first reads.Line
				check(t, json.NewDecoder(&out).Decode(&first))
				if first.Unsealed != tc.want || time.Since(start) != tc.takes {
					t.Errorf("edits without a checksum: %d after %s, want %d after %s", first.Unsealed, time.Since(start), tc.want, tc.takes)
				}
			})
		})
	}
}
