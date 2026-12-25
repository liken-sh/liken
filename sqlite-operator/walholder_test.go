package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	sqlite "github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

func createCopy(t *testing.T, dir string) *sqlite.Conn {
	t.Helper()
	check(t, os.MkdirAll(dir, 0755))
	db, err := sqlite.Open(filepath.Join(dir, "database.sqlite"))
	check(t, err)
	check(t, db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE sample (v TEXT); INSERT INTO sample VALUES ('visible')"))
	return db
}

// TestALogThatTheAgentReads has the locks of a connection that reads the whole log, as the
// first one does after a restart. The shared memory has nothing yet, so the plugin waits.
func TestALogThatTheAgentReads(t *testing.T) {
	dir := t.TempDir()
	defer createCopy(t, dir).Close()
	memory, err := os.OpenFile(filepath.Join(dir, "database.sqlite-shm"), os.O_RDWR, 0)
	check(t, err)
	defer memory.Close()
	const write, locks = 120, 3 // to write, to move the log into the file, and to recover
	check(t, unix.FcntlFlock(memory.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: write, Len: locks}))
	_, err = memory.WriteAt(make([]byte, 96), 0) // both headers
	check(t, err)
	_, err = openWAL(dir)
	equal(t, errors.Is(err, sqlite.BUSY_RECOVERY), true)
	equal(t, levelOf(err, 0), slog.LevelInfo)
	equal(t, levelOf(err, time.Hour), slog.LevelError)
	equal(t, levelOf(os.ErrNotExist, 0), slog.LevelError)
}

// The same test executable acts as each client so they cannot share
// SQLite state or file descriptors with the plugin.
func TestSQLiteProcess(t *testing.T) {
	dir := os.Getenv("SQLITE_TEST_COPY")
	switch os.Getenv("SQLITE_TEST_ROLE") {
	case "writer":
		db := createCopy(t, dir)
		// Deliberately leave PERSIST_WAL off to expose a missing plugin hold.
		_, err := os.Stdout.Write([]byte{1})
		check(t, err)
		_, err = io.ReadFull(os.Stdin, make([]byte, 1))
		check(t, err)
		check(t, db.Close())
	case "reader":
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "database.sqlite")+"?mode=ro")
		check(t, err)
		var value string
		check(t, db.QueryRowContext(t.Context(), "SELECT v FROM sample").Scan(&value))
		equal(t, value, "visible")
		check(t, db.Close())
	case "client":
		db, err := sqlite.OpenFlags(filepath.Join(dir, "database.sqlite"), sqlite.OPEN_READONLY)
		check(t, err)
		stmt, _, err := db.Prepare("SELECT v FROM sample")
		check(t, err)
		equal(t, stmt.Step(), true)
		equal(t, stmt.ColumnText(0), "visible")
		check(t, stmt.Close())
		check(t, db.Close())
	}
}

func child(ctx context.Context, dir, role string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteProcess$")
	cmd.Env = append(os.Environ(), "SQLITE_TEST_COPY="+dir, "SQLITE_TEST_ROLE="+role, "GORACE=atexit_sleep_ms=0")
	cmd.Stderr = os.Stderr
	return cmd
}

func startWriter(t *testing.T, ctx context.Context, dir string) func(bool) {
	t.Helper()
	cmd := child(ctx, dir, "writer")
	input, err := cmd.StdinPipe()
	check(t, err)
	output, err := cmd.StdoutPipe()
	check(t, err)
	check(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	ready := make([]byte, 1)
	_, err = io.ReadFull(output, ready)
	check(t, err)
	equal(t, ready[0], byte(1))
	return func(kill bool) {
		if kill {
			check(t, cmd.Process.Kill())
			var exit *exec.ExitError
			equal(t, errors.As(cmd.Wait(), &exit), true)
			return
		}
		_, err := input.Write([]byte{1})
		check(t, err)
		check(t, cmd.Wait())
	}
}

func TestReaderAfterAgentExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		kill bool
	}{{"clean", false}, {"killed", true}} {
		t.Run(tc.name, func(t *testing.T) {
			// Bound the readiness pipe and both children if one stops responding.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			dir := t.TempDir()
			stop := startWriter(t, ctx, dir)
			hold, err := openWAL(dir)
			check(t, err)
			defer hold.Close()
			stop(tc.kill)
			client := child(ctx, dir, "client")
			client.Stdout = os.Stdout
			check(t, client.Run())
			readOnlyFiles(t, dir)
			cmd := child(ctx, dir, "reader")
			cmd.Stdout = os.Stdout
			check(t, cmd.Run())
		})
	}
}

func readOnlyFiles(t *testing.T, dir string) {
	t.Helper()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		check(t, os.Chmod(filepath.Join(dir, "database.sqlite"+suffix), 0444))
	}
	check(t, os.Chmod(dir, 0555))
	t.Cleanup(func() { check(t, os.Chmod(dir, 0755)) })
}

func TestHoldAllowsCheckpointAndPersistsLog(t *testing.T) {
	dir := t.TempDir()
	db := createCopy(t, dir)
	hold, err := openWAL(dir)
	check(t, err)
	check(t, db.Exec("INSERT INTO sample VALUES ('later')"))
	_, _, err = db.WALCheckpoint("main", sqlite.CHECKPOINT_TRUNCATE)
	check(t, err)
	check(t, db.Close())
	check(t, hold.Close())
	_, err = os.Stat(filepath.Join(dir, "database.sqlite-wal"))
	check(t, err)
}

// TestTheLastHoldChangesNoFile has no agent and no program any more. With a damaged file,
// the log can have older pages than the database, so nobody but the agent moves them.
func TestTheLastHoldChangesNoFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	stop := startWriter(t, ctx, dir)
	hold, err := openWAL(dir)
	check(t, err)
	stop(true)
	files := func() (all []string) {
		for _, suffix := range []string{"", "-wal"} {
			data, err := os.ReadFile(filepath.Join(dir, "database.sqlite"+suffix))
			check(t, err)
			all = append(all, string(data))
		}
		return all
	}
	before := files()
	equal(t, len(before[1]) > 0, true)
	check(t, hold.Close())
	equal(t, slices.Equal(files(), before), true)
}

func TestRestartHoldsLogBeforeFirstRPC(t *testing.T) {
	// Bound the child process and its readiness pipe.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	w := startPlugin(t, nodeAPI(false))
	w.agent.answer.DatabaseUID = "db-2"
	w.agent.answer.Directory = w.copyDir("db-2")
	stop := startWriter(t, ctx, w.agent.answer.Directory)
	check(t, w.publish(ctx))
	w.restart(t)
	stop(false)
	readOnlyFiles(t, w.agent.answer.Directory)
	reader := child(ctx, w.agent.answer.Directory, "reader")
	reader.Stdout = os.Stdout
	check(t, reader.Run())
}
