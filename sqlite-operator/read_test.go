package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/reads/pod"
)

// readFile is the variable that turns the test binary into the subcommand
// "read". It is a process of its own for the same reason as a program.
const readFile = "READ_TEST_COPIES"

func init() {
	copies := os.Getenv(readFile)
	if copies == "" {
		return
	}
	if err := (pod.Places{Copies: copies, Agent: notify.New}).Serve(context.Background(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// reading is a read of the plugin that runs.
type reading struct {
	*bufio.Reader
	t    testing.TB
	c    *exec.Cmd
	said bytes.Buffer
}

// startRead does what the kubectl plugin does on the node, without pods/exec.
func (m *machine) startRead(r reads.Request) *reading {
	t := m.w.t
	t.Helper()
	r.UID = databaseUID
	request, err := json.Marshal(r)
	check(t, err)
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), readFile+"="+filepath.Dir(m.copyDir()))
	in, err := c.StdinPipe() // It stays open until the answer ended.
	check(t, err)
	out, err := c.StdoutPipe()
	check(t, err)
	running := &reading{Reader: bufio.NewReader(out), t: t, c: c}
	c.Stderr = &running.said
	check(t, c.Start())
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	_, err = in.Write(append(request, '\n'))
	check(t, err)
	return running
}

func (r *reading) rest() []byte {
	r.t.Helper()
	all, err := io.ReadAll(r)
	check(r.t, err)
	if err := r.c.Wait(); err != nil {
		r.t.Fatalf("the read ended with %v: %s", err, r.said.String())
	}
	return all
}

// size takes the first line of a backup.
func (r *reading) size() int64 {
	r.t.Helper()
	line, err := r.ReadBytes('\n')
	check(r.t, err)
	var first reads.Line
	check(r.t, json.Unmarshal(line, &first))
	return first.Size
}

// TestTheReadsOfThePlugin reads the copies of two agents that run, and then
// restores a backup with the statements of the guide.
func TestTheReadsOfThePlugin(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper")
	a, b := w.nodes["a"].start().use(), w.nodes["b-keeper"].start().use()
	a.program.set("film-1", 7)
	a.program.set("film-2", 8)
	b.program.sees("film-2", 8)

	want := `{"columns":["id","position"]}` + "\n" + `{"row":["film-1",7]}` + "\n" + `{"row":["film-2",8]}` + "\n" + `{"end":{"rows":2}}` + "\n"
	got := string(b.startRead(reads.Request{CatchUp: true, Query: "SELECT id, position FROM plays ORDER BY id"}).rest())
	if got != want {
		t.Errorf("the copy has\n%s\nwant\n%s", got, want)
	}

	in := b.startRead(reads.Request{CatchUp: true, Backup: true})
	size := in.size()
	pages := in.rest()[:size]
	backup := filepath.Join(t.TempDir(), "progress.sqlite")
	check(t, os.WriteFile(backup, pages, 0o400))
	check(t, os.Chmod(filepath.Dir(backup), 0o500)) // as on a claim that is mounted read-only
	t.Cleanup(func() { os.Chmod(filepath.Dir(backup), 0o700) })

	check(t, a.program.exec("DELETE FROM plays WHERE id = 'film-1'"))
	a.program.set("film-2", 9)
	a.program.set("film-3", 1)
	b.program.sees("film-3", 1)

	check(t, a.program.exec("ATTACH 'file:"+backup+"?mode=ro' AS backup"))
	for _, step := range []struct {
		conflict string
		film2    int
	}{
		{"DO NOTHING", 9},
		{"DO UPDATE SET position = excluded.position WHERE position IS NOT excluded.position", 8},
	} {
		check(t, a.program.exec(strings.Join([]string{"BEGIN IMMEDIATE",
			"INSERT INTO main.plays (id, position) SELECT id, position FROM backup.plays WHERE true ON CONFLICT (id) " + step.conflict,
			"COMMIT"}, ";")))
		b.program.sees("film-1", 7)
		b.program.sees("film-2", step.film2)
		b.program.sees("film-3", 1)
	}
}

// TestTheAgentGoesOnDuringABackup has a backup that waits in its middle. The
// backup and the agent use two implementations of SQLite, and each has to
// respect the locks of the other.
func TestTheAgentGoesOnDuringABackup(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper")
	a, b := w.nodes["a"].start().use(), w.nodes["b-keeper"].start().use()
	const many = 300 // rows of a page each
	check(t, b.program.exec(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i LIMIT `+fmt.Sprint(many)+`)
		INSERT INTO plays SELECT printf('film-%03000d', i), 1 FROM i`))
	moment := 1
	next := func() {
		moment++
		check(t, b.program.exec(`UPDATE plays SET position = ? WHERE id LIKE 'film-%'`, moment))
		a.program.set("other", moment)
		b.program.sees("other", moment) // The agent of b merges.
	}
	// The log starts again with another salt.
	salt := func() string {
		raw, err := os.ReadFile(filepath.Join(b.copyDir(), "database.sqlite-wal"))
		check(t, err)
		return string(raw[16:24])
	}
	start := salt()
	eventually(t, "the agent empties the log", func() bool { next(); return salt() != start })
	eventually(t, "the other node has the rows", func() bool {
		return a.program.number(`SELECT count(*) FROM plays WHERE id LIKE 'film-%'`) == many
	})

	// The keeper's user cannot write the directory either.
	check(t, os.Chmod(b.copyDir(), 0o555))
	t.Cleanup(func() { os.Chmod(b.copyDir(), 0o755) })
	in := b.startRead(reads.Request{Backup: true})
	size := in.size()
	first := make([]byte, size/4)
	_, err := io.ReadFull(in, first)
	check(t, err)
	taken := moment
	// A backup that reads only the database file lets the log start again once.
	next()
	next()
	held, before := salt(), b.blockedCheckpoints()
	for range 50 {
		next()
		if salt() != held {
			t.Fatal("the agent emptied the log under the backup")
		}
		if b.blockedCheckpoints() >= before+2 {
			break
		}
	}
	if got := b.blockedCheckpoints(); got < before+2 {
		t.Fatalf("the backup held up %d attempts to empty the log, want 2", got-before)
	}

	name := filepath.Join(t.TempDir(), "backup.sqlite")
	check(t, os.WriteFile(name, append(first, in.rest()...)[:size], 0o600))
	c, err := sqlite3.OpenFlags(name, sqlite3.OPEN_READONLY)
	check(t, err)
	defer c.Close()
	for _, tc := range []struct{ sql, want string }{
		{"SELECT group_concat(integrity_check) FROM pragma_integrity_check", "ok"},
		{"SELECT count(*) || ' at ' || group_concat(DISTINCT position) FROM plays WHERE id LIKE 'film-%'", fmt.Sprintf("%d at %d", many, taken)},
	} {
		stmt, _, err := c.Prepare(tc.sql)
		check(t, err)
		stmt.Step()
		if got := stmt.ColumnText(0); got != tc.want || stmt.Err() != nil {
			t.Errorf("%s gives %q, %v, want %q", tc.sql, got, stmt.Err(), tc.want)
		}
		check(t, stmt.Close())
	}
	eventually(t, "the agent empties the log again", func() bool { next(); return salt() != held })
}

func (m *machine) blockedCheckpoints() (n int) {
	for line := range strings.Lines(m.scrape()) {
		if strings.HasPrefix(line, "sqlite_checkpoints_blocked_total{") {
			fmt.Sscan(line[strings.LastIndex(line, " ")+1:], &n)
		}
	}
	return n
}
