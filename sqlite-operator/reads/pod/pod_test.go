package pod

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
	"github.com/liken-sh/liken/sqlite-operator/reads"
)

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// aCopy is a copy as the agent makes it, with the connection of a program.
func aCopy(t testing.TB, dir, sql string) *sqlite3.Conn {
	t.Helper()
	check(t, os.MkdirAll(dir, 0o755))
	c, err := sqlite3.Open(filepath.Join(dir, "database.sqlite"))
	check(t, err)
	t.Cleanup(func() { c.Close() })
	check(t, c.Exec(`PRAGMA journal_mode = WAL; PRAGMA wal_autocheckpoint = 0;
		CREATE TABLE liken_state(seq INTEGER NOT NULL, sealed_through INTEGER NOT NULL); INSERT INTO liken_state VALUES (0, 0);`+sql))
	return c
}

// unused closes the last connection to a copy and leaves its log, as the agent does.
func unused(t testing.TB, c *sqlite3.Conn) {
	t.Helper()
	_, err := c.FileControl("main", sqlite3.FCNTL_PERSIST_WAL, true)
	check(t, err)
	check(t, c.Close())
}

// ask gives the lines of the answer.
func ask(ctx context.Context, p Places, r reads.Request) (lines []reads.Line, err error) {
	request, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	in, open := io.Pipe()
	defer open.Close()
	go open.Write(append(request, '\n'))
	var out bytes.Buffer
	if err := p.Serve(ctx, in, &out); err != nil {
		return nil, err
	}
	for d := json.NewDecoder(&out); d.More(); {
		var line reads.Line
		if err := d.Decode(&line); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, nil
}

func TestTheCopyOfARequest(t *testing.T) {
	p := Places{Keeper: t.TempDir(), Copies: t.TempDir()}
	aCopy(t, p.Keeper, `CREATE TABLE t(v); INSERT INTO t VALUES ('of the keeper')`)
	aCopy(t, filepath.Join(p.Copies, "uid-1"), `CREATE TABLE t(v); INSERT INTO t VALUES ('of the agent')`)
	check(t, os.Mkdir(filepath.Join(p.Copies, "uid-2"), 0o755))
	noLog := filepath.Join(p.Copies, "uid-3")
	check(t, os.Mkdir(noLog, 0o755))
	check(t, os.WriteFile(filepath.Join(noLog, "database.sqlite"), nil, 0o666))
	for _, tc := range []struct{ uid, row, refusal string }{
		{"", `"of the keeper"`, ""},
		{"uid-1", `"of the agent"`, ""},
		{"uid-2", "", "no copy"},
		{"uid-3", "", "no copy"},
		{"../copies/uid-1", "", "is not the UID"},
	} {
		t.Run(tc.uid, func(t *testing.T) {
			lines, err := ask(t.Context(), p, reads.Request{UID: tc.uid, Query: "SELECT v FROM t"})
			if tc.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refusal) {
					t.Fatalf("the error is %v, want one with %q", err, tc.refusal)
				}
				return
			}
			check(t, err)
			if got := string(lines[1].Row[0]); got != tc.row {
				t.Errorf("the row is %s, want %s", got, tc.row)
			}
		})
	}
	if _, err := os.Lstat(filepath.Join(noLog, "database.sqlite-wal")); !os.IsNotExist(err) {
		t.Errorf("a read made a log: %v", err)
	}
}

func TestARequestThatIsNotOne(t *testing.T) {
	for _, in := range []string{"", "{}", "no JSON\n", strings.Repeat(" ", reads.MaxRequest) + "{}\n"} {
		if err := (Places{Keeper: t.TempDir()}).Serve(t.Context(), strings.NewReader(in), io.Discard); err == nil || !strings.Contains(err.Error(), "the request of the plugin") {
			t.Errorf("a request of %d bytes gives %v", len(in), err)
		}
	}
}

func TestCatchUp(t *testing.T) {
	dir := t.TempDir()
	aCopy(t, dir, `CREATE TABLE t(v)`)
	request := reads.Request{Query: "SELECT v FROM t", CatchUp: true}
	for _, tc := range []struct {
		name string
		hold bool
		want string
	}{{"in time", false, ""}, {"not in time", true, "did not catch up with the other nodes within 1m0s"}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				agent := notifytest.New()
				defer agent.Stop()
				if tc.hold {
					agent.Hold()
				}
				var asked string
				p := Places{Keeper: dir, Agent: func(socket string) *notify.Client { asked = socket; return agent.Client() }}
				start := time.Now()
				_, err := ask(t.Context(), p, request)
				if tc.want == "" {
					check(t, err)
				} else if err == nil || !strings.Contains(err.Error(), tc.want) || time.Since(start) != reads.CatchUpFor {
					t.Errorf("after %s the error is %v, want one with %q", time.Since(start), err, tc.want)
				}
				if asked != filepath.Join(dir, "notify.sock") {
					t.Errorf("the socket is %s", asked)
				}
			})
		})
	}
}

func TestThePluginGoesAway(t *testing.T) {
	const endless = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) `
	goesAway := func(t *testing.T, sql string, out io.Writer, when <-chan struct{}) {
		dir := t.TempDir()
		aCopy(t, dir, `CREATE TABLE t(v)`)
		in, open := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- Places{Keeper: dir}.Serve(t.Context(), in, out) }()
		request, err := json.Marshal(reads.Request{Query: sql})
		check(t, err)
		_, err = open.Write(append(request, '\n'))
		check(t, err)
		<-when
		check(t, open.Close())
		select {
		case err := <-done:
			if err == nil || err.Error() != "the plugin went away" {
				t.Errorf("the read ended with %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the statement still runs")
		}
	}
	t.Run("while SQLite computes", func(t *testing.T) {
		now := make(chan struct{})
		close(now)
		goesAway(t, endless+`SELECT count(*) FROM n`, io.Discard, now)
	})
	t.Run("while nobody takes the rows", func(t *testing.T) {
		out := stuck{make(chan struct{})}
		goesAway(t, endless+`SELECT i FROM n`, out, out.writing)
	})
}

// stuck is an output whose first write never ends.
type stuck struct{ writing chan struct{} }

func (s stuck) Write([]byte) (int, error) { close(s.writing); select {} }
