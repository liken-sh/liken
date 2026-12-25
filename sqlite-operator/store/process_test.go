package store

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

var (
	kills    = flag.Int("kills", 5, "how many processes the kill test kills")
	killSeed = flag.Uint64("kills.seed", 1, "the seed of the writes, and of the time of each kill, in the kill test")
)

const processSchema = `
CREATE TABLE t (k INTEGER NOT NULL PRIMARY KEY, a TEXT, writes INTEGER NOT NULL DEFAULT 1) WITHOUT ROWID;
CREATE TABLE writers (name TEXT NOT NULL PRIMARY KEY, commits INTEGER NOT NULL);`

// The test binary runs itself again as a program of the node.
//
// No test has a directory for temporary files, because the container of the agent has a
// read-only root and no /tmp.
func TestMain(m *testing.M) {
	if err := os.Setenv("SQLITE_TMPDIR", "/no/such/directory"); err != nil {
		panic(err)
	}
	if dir := os.Getenv("STORE_TEST_WRITER"); dir != "" {
		commits, _ := strconv.Atoi(os.Getenv("STORE_TEST_COMMITS"))
		seed, _ := strconv.ParseUint(os.Getenv("STORE_TEST_SEED"), 10, 64)
		sizes := []int{1, 2, 200}
		if rows, _ := strconv.Atoi(os.Getenv("STORE_TEST_ROWS")); rows > 0 {
			sizes = []int{rows}
		}
		if err := writer(dir, os.Getenv("STORE_TEST_NAME"), commits, sizes, rand.New(rand.NewPCG(seed, 1))); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if dir := os.Getenv("STORE_TEST_EMPTIER"); dir != "" {
		fmt.Fprintln(os.Stderr, emptier(dir))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// writer commits transactions of one of the sizes, and counts them in the same
// transaction. With commits 0 it writes until somebody kills it.
func writer(dir, name string, commits int, sizes []int, pick *rand.Rand) error {
	c, err := openProgram(dir + "/" + FileName)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Exec(`PRAGMA busy_timeout = 60000; PRAGMA synchronous = NORMAL; PRAGMA cache_size = 50`); err != nil {
		return err
	}
	for i := 0; commits == 0 || i < commits; i++ {
		rows := sizes[pick.IntN(len(sizes))]
		sql := fmt.Sprintf(`BEGIN IMMEDIATE;
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
			INSERT INTO t SELECT (%d + i * 2399) %% 5000, hex(randomblob(40)), 1 FROM n WHERE true
			ON CONFLICT DO UPDATE SET a = excluded.a, writes = writes + 1;
			DELETE FROM t WHERE k = %d;
			INSERT INTO writers VALUES (%s, 1) ON CONFLICT DO UPDATE SET commits = commits + 1;
			COMMIT`, rows, pick.IntN(5000), pick.IntN(5000), sqlite3.Quote(name))
		if err := c.Exec(sql); err != nil {
			return fmt.Errorf("commit %d: %w", i, err)
		}
	}
	return nil
}

func startWriter(t *testing.T, dir, name string, commits int, seed uint64) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), "STORE_TEST_WRITER="+dir, "STORE_TEST_NAME="+name, fmt.Sprint("STORE_TEST_COMMITS=", commits), fmt.Sprint("STORE_TEST_SEED=", seed))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// merge puts rows of another site and seals what the programs wrote, as the
// agent does all the time.
func merge(t *testing.T, s *Store, pick *rand.Rand, n int64) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) error {
		for i := range int64(5) {
			key := replica.Key{Table: "t", Values: []replica.Value{whole(pick.Int64N(5000))}}
			current, found, err := tx.Row(key)
			if err != nil {
				return err
			}
			var old *replica.Version
			if found {
				old = &current.Version
			}
			columns := []replica.Column{{Name: "a", Value: str("merged")}}
			if err := tx.Put(replica.Row{Key: key, Version: replica.Next(old, time.Now().UnixMilli(), 5, n*5+i+1, false, columns)}); err != nil {
				return err
			}
		}
		state, err := tx.State()
		if err != nil {
			return err
		}
		if err := tx.Changes(state.SealedThrough, func(c replica.Change) bool {
			if !c.Sealed {
				err = tx.Seal(c.Key, c.Seq, c.Row.Sum())
			}
			return err == nil
		}); err != nil {
			return err
		}
		state.SealedThrough = state.Seq
		return tx.SetState(state)
	}); err != nil {
		t.Fatal(err)
	}
}

// checkCopy checks the file, the shadow rows, and every sealed row.
func checkCopy(t *testing.T, s *Store, c *sqlite3.Conn) {
	t.Helper()
	if err := s.Check(); err != nil {
		t.Error(err)
	}
	if n := count(t, c, `SELECT count(*) FROM liken_sync_t AS s WHERE liken_dead <> NOT EXISTS (SELECT 1 FROM t WHERE t.k = s.k)`); n != 0 {
		t.Errorf("%d shadow rows are wrong about whether the row is deleted", n)
	}
	if n := count(t, c, `SELECT count(*) FROM t WHERE k NOT IN (SELECT k FROM liken_sync_t)`); n != 0 {
		t.Errorf("%d rows have no version", n)
	}
	seen := map[int64]bool{}
	for _, change := range changes(t, s, 0) {
		if seen[change.Seq] {
			t.Errorf("two rows have the counter %d", change.Seq)
		}
		seen[change.Seq] = true
		if change.Sealed && change.Sum != change.Row.Sum() {
			t.Errorf("the contents of the sealed row %+v do not match its checksum", change.Row)
		}
	}
}

func TestProcessesWriteWhileTheStoreMerges(t *testing.T) {
	const writers, commits = 3, 60
	dir := t.TempDir()
	s := openStore(t, dir, processSchema)
	reports := watch(t, s)
	done := make(chan error, writers)
	for i := range writers {
		cmd := startWriter(t, dir, fmt.Sprint("writer ", i), commits, uint64(i))
		go func() { done <- cmd.Wait() }()
	}
	pick := rand.New(rand.NewPCG(1, 0))
	var last Commit
	merges := int64(0)
	for running := writers; running > 0; {
		select {
		case err := <-done:
			running--
			if err != nil {
				t.Error(err)
			}
		case last = <-reports:
			if last.Err != nil || last.Rescan {
				t.Errorf("got the report %+v", last)
			}
		default:
			merge(t, s, pick, merges)
			merges++
			if _, err := s.Checkpoint(200); err != nil {
				t.Error(err)
			}
			if merges%5 == 0 {
				emptyLog(t, s, 0, 20*time.Millisecond)
			}
		}
	}
	c := program(t, dir)
	if n := count(t, c, `SELECT sum(commits) FROM writers`); n != writers*commits {
		t.Errorf("the file has %d commits, want %d", n, writers*commits)
	}
	// The last edit of a program is in a report, or in the one that waits.
	newest := count(t, c, `SELECT max(s) FROM (SELECT max(liken_seq) AS s FROM liken_sync_t WHERE liken_site <> 5 UNION ALL SELECT max(liken_seq) FROM liken_sync_writers)`)
	if last.Seq < newest {
		until(t, reports, "the last commit", func(c Commit) bool { return c.Seq >= newest })
	}
	checkCopy(t, s, c)
	t.Logf("%d merges between %d commits", merges, writers*commits)
}

func TestKilledProcesses(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, processSchema)
	c := program(t, dir)
	reports := watch(t, s)
	t.Logf("-kills.seed=%d", *killSeed)
	pick := rand.New(rand.NewPCG(*killSeed, 0))
	for i := range *kills {
		cmd := startWriter(t, dir, fmt.Sprint("writer ", i), 0, pick.Uint64())
		// The kill comes after the first commit, at any point of a later one.
		before := count(t, c, `SELECT seq FROM liken_state`)
		until(t, reports, "a commit of the writer", func(c Commit) bool { return c.Seq > before })
		for range pick.IntN(200) {
			count(t, c, `SELECT count(*) FROM t`)
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
		merge(t, s, pick, int64(i))
		emptyLog(t, s, 0, 20*time.Millisecond)
	}
	checkCopy(t, s, c)
}
