package main

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// slowAgent answers each wait after some time, on a connection of its own.
func slowAgent(t *testing.T, after time.Duration) func(context.Context) (net.Conn, error) {
	return func(context.Context) (net.Conn, error) {
		client, agent := net.Pipe()
		go func() {
			defer agent.Close()
			r := bufio.NewScanner(agent)
			if !r.Scan() {
				return
			}
			var n int64
			if _, through, ok := strings.Cut(r.Text(), `"through":`); ok {
				fmt.Sscanf(through, "%d", &n)
			}
			time.Sleep(after)
			fmt.Fprintf(agent, "{\"durable\":%d,\"overwritten\":[]}\n", n)
		}()
		return client, nil
	}
}

func TestTrickleDoesNotWaitForTheAnswerBeforeTheNextEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		phases := make(chan string)
		go func() {
			phases <- "alone"
			time.Sleep(2050 * time.Millisecond)
			phases <- "import"
			time.Sleep(1050 * time.Millisecond)
			close(phases)
		}()
		var lines, out strings.Builder
		must(t, trickle(t.Context(), &lines, fixture(t), slowAgent(t, time.Second), 200*time.Millisecond, phases))
		must(t, reportTrickle(strings.NewReader(lines.String()), &out))
		want := `alone	wait for the lock	10	0.000	0.000	0.000
alone	lock to durable	10	1000.000	1000.000	1000.000
alone	commit to durable	10	1000.000	1000.000	1000.000
alone	start to durable	10	1000.000	1000.000	1000.000
import	wait for the lock	5	0.000	0.000	0.000
import	lock to durable	5	1000.000	1000.000	1000.000
import	commit to durable	5	1000.000	1000.000	1000.000
import	start to durable	5	1000.000	1000.000	1000.000
`
		if out.String() != want {
			t.Fatalf("got\n%swant\n%s", out.String(), want)
		}
	})
}

// The one connection of the fixture stands for the lock.
func TestTrickleMeasuresTheWaitForTheLockApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := fixture(t)
		phases := make(chan string)
		go func() {
			phases <- "import"
			time.Sleep(100 * time.Millisecond)
			lock, err := db.Conn(t.Context())
			if err != nil {
				t.Error(err)
				close(phases)
				return
			}
			time.Sleep(time.Second)
			lock.Close()
			time.Sleep(50 * time.Millisecond)
			close(phases)
		}()
		var lines, out strings.Builder
		must(t, trickle(t.Context(), &lines, db, slowAgent(t, 2*time.Second), 200*time.Millisecond, phases))
		must(t, reportTrickle(strings.NewReader(lines.String()), &out))
		for _, want := range []string{"wait for the lock\t2\t0.000\t0.000\t900.000\n", "lock to durable\t2\t2000.000\t2000.000\t2000.000\n", "start to durable\t2\t2000.000\t2000.000\t2900.000\n"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("got\n%swant %q", out.String(), want)
			}
		}
	})
}

// The agent allows 256 connections for each copy.
func TestTrickleLeavesOutEditsWhenTooManyWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		phases := make(chan string)
		go func() {
			phases <- "import"
			time.Sleep(60100 * time.Millisecond)
			close(phases)
		}()
		var lines, out strings.Builder
		must(t, trickle(t.Context(), &lines, fixture(t), slowAgent(t, 100*time.Second), 200*time.Millisecond, phases))
		must(t, reportTrickle(strings.NewReader(lines.String()), &out))
		want := `import	wait for the lock	200	0.000	0.000	0.000
import	lock to durable	200	100000.000	100000.000	100000.000
import	commit to durable	200	100000.000	100000.000	100000.000
import	start to durable	200	100000.000	100000.000	100000.000
import	edits left out because 200 others waited	100
`
		if out.String() != want {
			t.Fatalf("got\n%swant\n%s", out.String(), want)
		}
	})
}

// lockedText is read while answers still arrive.
type lockedText struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *lockedText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// A connection that breaks, or a guest that ends, takes no number with it that
// was there before.
func TestTrickleWritesEachNumberWhenItIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		phases := make(chan string, 1)
		phases <- "import"
		var lines lockedText
		var out strings.Builder
		done := make(chan error)
		go func() {
			done <- trickle(ctx, &lines, fixture(t), slowAgent(t, 500*time.Millisecond), 200*time.Millisecond, phases)
		}()
		time.Sleep(1050 * time.Millisecond)
		synctest.Wait()
		must(t, reportTrickle(strings.NewReader(lines.String()), &out))
		cancel()
		<-done
		time.Sleep(time.Second)
		for _, want := range []string{"lock to durable\t2\t500.000\t500.000\t500.000\n", "edits without an answer\t3\n"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("got\n%swant %q", out.String(), want)
			}
		}
	})
}

// Another program commits an edit during each wait. The next wait starts after it,
// so it covers exactly the rows of the import.
func TestImportWaitsForAllItsRows(t *testing.T) {
	for _, c := range []struct {
		each, wait, transactions int
		waits                    string
	}{
		{10, 10, 1, "0-10"},
		{3, 10, 4, "0-10"},
		{3, 6, 4, "0-6 7-11"},
		{20, 5, 2, "0-5 6-11"},
	} {
		t.Run(fmt.Sprintf("%d in each, durable every %d", c.each, c.wait), func(t *testing.T) {
			db := fixture(t)
			var waits []string
			dial := func(context.Context) (net.Conn, error) {
				client, agent := net.Pipe()
				go func() {
					defer agent.Close()
					for r := bufio.NewScanner(agent); r.Scan(); {
						var from, through int
						fmt.Sscanf(r.Text(), `{"wait":{"site":"7","from":%d,"through":%d}}`, &from, &through)
						waits = append(waits, fmt.Sprintf("%d-%d", from, through))
						if _, err := db.Exec("INSERT INTO edits(id,value) VALUES(?,'other')", fmt.Sprintf("other-%d", through)); err != nil {
							return
						}
						fmt.Fprintf(agent, "{\"durable\":%d}\n", through)
					}
				}()
				return client, nil
			}
			var out strings.Builder
			must(t, importRows(t.Context(), &out, db, dial, 10, c.each, c.wait))
			if !strings.HasPrefix(out.String(), fmt.Sprintf("10\t%d\t", c.transactions)) {
				t.Error(out.String())
			}
			if got := strings.Join(waits, " "); got != c.waits {
				t.Errorf("waits %s, want %s", got, c.waits)
			}
			var rows int
			must(t, db.QueryRow("SELECT count(*) FROM edits WHERE value=?", importValue).Scan(&rows))
			if rows != 10 {
				t.Error(rows)
			}
		})
	}
}

func TestBehindLockMeasuresTheAnswerAndNotTheOtherProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out strings.Builder
		must(t, behindLock(t.Context(), &out, fixture(t), fixture(t), slowAgent(t, time.Second), 10*time.Second, 2))
		if want := "another program holds a transaction for 10s\tcommit to durable\t2\t1000.000\t1000.000\t1000.000\n"; out.String() != want {
			t.Fatalf("got %q, want %q", out.String(), want)
		}
	})
}

func TestImportIntoAPlainDatabase(t *testing.T) {
	dir := t.TempDir()
	var out strings.Builder
	must(t, importPlain(t.Context(), &out, dir, 10, 3))
	if !strings.HasPrefix(out.String(), "10\t4\t") || !strings.HasSuffix(out.String(), "\t-\n") {
		t.Fatal(out.String())
	}
	db, err := sql.Open("sqlite", "file:"+dir+"/plain.sqlite")
	must(t, err)
	defer db.Close()
	var rows int
	must(t, db.QueryRow("SELECT count(*) FROM edits WHERE value=?", importValue).Scan(&rows))
	if rows != 10 {
		t.Fatal(rows)
	}
}
