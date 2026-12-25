package pod

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

const plays = `CREATE TABLE plays(id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0);
	CREATE INDEX by_position ON plays(position);
	INSERT INTO plays VALUES ('a', 1), ('b', 2);`

func TestQueryGivesEachType(t *testing.T) {
	p := Places{Keeper: t.TempDir()}
	aCopy(t, p.Keeper, plays)
	lines, err := ask(t.Context(), p, reads.Request{Query: `
		-- the largest integer does not fit into a float64
		SELECT 9223372036854775807 AS i, 1.0 AS r, 9e999 AS inf, 'é <b>' AS t, CAST(x'61ff' AS TEXT) AS bad, x'00ff' AS b, x'' AS none, NULL AS n
		UNION ALL SELECT id, position, 0, 0, 0, 0, 0, 0 FROM plays WHERE id = 'a'; -- a comment
		`})
	check(t, err)
	got, err := json.Marshal(lines)
	check(t, err)
	var plain strings.Builder
	for _, line := range lines {
		check(t, send(&plain, line))
	}
	want := `{"columns":["i","r","inf","t","bad","b","none","n"]}
{"row":[9223372036854775807,1.0,{"real":"+Inf"},"é <b>",{"text":"61ff"},{"blob":"00ff"},{"blob":""},null]}
{"row":["a",1,0,0,0,0,0,0]}
{"end":{"rows":2}}
`
	if plain.String() != want {
		t.Errorf("the answer is %s\nwant %s\n%s", plain.String(), want, got)
	}
}

func TestQueryReads(t *testing.T) {
	p := Places{Keeper: t.TempDir()}
	aCopy(t, p.Keeper, plays)
	for _, tc := range []struct {
		sql  string
		rows int64
	}{
		{"SELECT * FROM plays WHERE position > 5", 0},
		{"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 5) SELECT i FROM n", 5},
		{"VALUES (1), (2), (3)", 3},
		{"PRAGMA table_info(plays)", 2},
		{"SELECT name FROM pragma_table_info('plays')", 2},
		{"PRAGMA Integrity_Check", 1},
		{"PRAGMA page_count", 1},
		{"SELECT count(*) FROM sqlite_schema", 1},
		{";; SELECT 1 ;; /* the end */", 1},
		// No file for it: the root of the pod is read-only.
		{"SELECT * FROM plays ORDER BY hex(id) DESC", 2},
	} {
		t.Run(tc.sql, func(t *testing.T) {
			lines, err := ask(t.Context(), p, reads.Request{Query: tc.sql})
			check(t, err)
			if end := lines[len(lines)-1].End; end == nil || end.Rows != tc.rows {
				t.Errorf("the end is %+v, want %d rows", end, tc.rows)
			}
		})
	}
}

// files has the contents of everything in the directory of the copy. The
// shared memory is left out, because each reader marks its place there.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	entries, err := os.ReadDir(dir)
	check(t, err)
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		check(t, err)
		if strings.HasSuffix(e.Name(), "-shm") {
			raw = nil
		}
		found[e.Name()] = string(raw)
	}
	return found
}

func TestQueryCannotWrite(t *testing.T) {
	const notARead, two = "only a statement that reads", "more than one statement"
	p := Places{Keeper: t.TempDir()}
	aCopy(t, p.Keeper, plays)
	other := filepath.Join(t.TempDir(), "other.sqlite")
	before := files(t, p.Keeper)
	for _, tc := range []struct{ sql, refusal string }{
		{"INSERT INTO plays VALUES ('c', 3)", notARead},
		{"INSERT INTO plays VALUES ('a', 3) ON CONFLICT DO UPDATE SET position = 3 RETURNING id", notARead},
		{"REPLACE INTO plays VALUES ('a', 3)", notARead},
		{"UPDATE plays SET position = 3", notARead},
		{"DELETE FROM plays RETURNING id", notARead},
		{"WITH x AS (SELECT 'a' AS id) DELETE FROM plays WHERE id IN (SELECT id FROM x)", notARead},
		{"CREATE TABLE x(a)", notARead},
		{"CREATE TEMP TABLE x(a)", notARead},
		{"CREATE VIEW x AS SELECT 1", notARead},
		{"CREATE TEMP TRIGGER x AFTER INSERT ON plays BEGIN SELECT 1; END", notARead},
		{"DROP TABLE plays", notARead},
		{"DROP INDEX by_position", notARead},
		{"ALTER TABLE plays ADD COLUMN x", notARead},
		{"REINDEX", notARead},
		{"ANALYZE", notARead},
		{"VACUUM", notARead},
		{fmt.Sprintf("VACUUM INTO '%s'", other), notARead},
		{fmt.Sprintf("ATTACH '%s' AS other", other), notARead},
		{"ATTACH ':memory:' AS other", notARead},
		{"DETACH main", notARead},
		{"BEGIN IMMEDIATE", notARead},
		{"SAVEPOINT x", notARead},
		{"COMMIT", notARead},
		{"PRAGMA query_only = OFF", notARead},
		{"PRAGMA writable_schema = ON", notARead},
		{"PRAGMA journal_mode = DELETE", notARead},
		{"PRAGMA main.journal_mode(DELETE)", notARead},
		{"PRAGMA user_version = 5", notARead},
		{"PRAGMA schema_version = 5", notARead},
		{"PRAGMA wal_checkpoint(TRUNCATE)", notARead},
		{"PRAGMA wal_checkpoint", notARead},
		{"PRAGMA incremental_vacuum", notARead},
		{"PRAGMA optimize", notARead},
		{"SELECT * FROM pragma_wal_checkpoint", "no such table"},
		{"SELECT 1; DELETE FROM plays", two},
		{"SELECT 1;; DELETE FROM plays", two},
		{"SELECT 1; SELECT 2", two},
		{"", "no statement"},
		{" ; -- nothing", "no statement"},
		{"SELEC 1", "syntax error"},
		{"SELECT x FROM missing", "no such table: missing"},
	} {
		t.Run(tc.sql, func(t *testing.T) {
			lines, err := ask(t.Context(), p, reads.Request{Query: tc.sql})
			if err == nil || !strings.Contains(err.Error(), tc.refusal) {
				t.Errorf("it gives %+v and %v, want an error with %q", lines, err, tc.refusal)
			}
		})
	}
	after := files(t, p.Keeper)
	for name := range after {
		if after[name] != before[name] {
			t.Errorf("%s has other contents than before", name)
		}
	}
	if len(after) != len(before) {
		t.Errorf("the directory has %d files, want %d", len(after), len(before))
	}
	if _, err := os.Lstat(other); !os.IsNotExist(err) {
		t.Errorf("a statement made another file: %v", err)
	}
}

// TestTheKernelRefusesAWrite looks at the descriptor of the database, because
// root can write a file whatever its mode is.
func TestTheKernelRefusesAWrite(t *testing.T) {
	dir := t.TempDir()
	unused(t, aCopy(t, dir, plays))
	name := filepath.Join(dir, "database.sqlite")
	c, err := open(t.Context(), dir)
	check(t, err)
	defer c.Close()
	links, err := os.ReadDir("/proc/self/fd")
	check(t, err)
	found := 0
	for _, link := range links {
		if target, _ := os.Readlink("/proc/self/fd/" + link.Name()); target != name {
			continue
		}
		var fd uintptr
		fmt.Sscan(link.Name(), &fd)
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		check(t, err)
		if flags&unix.O_ACCMODE != unix.O_RDONLY {
			t.Errorf("the file is open with the flags %#x", flags)
		}
		found++
	}
	if found != 1 {
		t.Errorf("the file is open %d times", found)
	}
}

// TestWithoutAPlaceForTemporaryFiles has a pod whose root cannot be written.
func TestWithoutAPlaceForTemporaryFiles(t *testing.T) {
	t.Setenv("SQLITE_TMPDIR", filepath.Join(t.TempDir(), "missing"))
	p := Places{Keeper: t.TempDir()}
	aCopy(t, p.Keeper, plays+`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 60000) INSERT INTO plays SELECT i || hex(randomblob(150)), i FROM n;`)
	for name, r := range map[string]reads.Request{
		"a sort":       {Query: `SELECT position FROM plays ORDER BY substr(id, 9)`},
		"a set":        {Query: `SELECT count(DISTINCT substr(id, 9)) FROM plays`},
		"an own index": {Query: `SELECT count(*) FROM (SELECT DISTINCT substr(id, 9) AS s FROM plays) a JOIN (SELECT DISTINCT substr(id, 9) AS s FROM plays) b USING (s)`},
		"a check":      {Query: `PRAGMA integrity_check`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ask(t.Context(), p, r)
			check(t, err)
		})
	}
	t.Run("a backup", func(t *testing.T) {
		never := func(context.Context) (bool, error) { return false, nil }
		check(t, backup(t.Context(), p.Keeper, never, io.Discard))
	})
	t.Run("too much for the memory", func(t *testing.T) {
		_, err := ask(t.Context(), p, reads.Request{Query: tooMuch})
		if err == nil || !strings.Contains(err.Error(), "more than 256 MiB") {
			t.Errorf("the error is %v", err)
		}
	})
}

const tooMuch = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 400) SELECT randomblob(1000000) AS b FROM n ORDER BY b`

func TestAStatementThatNeedsTooMuchMemory(t *testing.T) {
	p := Places{Keeper: t.TempDir()}
	aCopy(t, p.Keeper, plays)
	_, err := ask(t.Context(), p, reads.Request{Query: tooMuch})
	if err == nil || !strings.Contains(err.Error(), "more than 256 MiB") {
		t.Errorf("the error is %v", err)
	}
}
