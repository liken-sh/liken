package notify_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// aCopy has the table of a program, and the table of the agent with a trigger
// that counts as the ones of the agent do.
func aCopy() *sql.DB {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		panic(err)
	}
	db.SetMaxOpenConns(1) // Each connection would have a database of its own.
	if _, err := db.Exec(`
		CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL DEFAULT 0);
		CREATE TABLE liken_state (id INTEGER PRIMARY KEY, site INTEGER NOT NULL, seq INTEGER NOT NULL);
		INSERT INTO liken_state VALUES (1, 5077331094372291473, 41);
		CREATE TRIGGER counts AFTER INSERT ON plays BEGIN UPDATE liken_state SET seq = seq + 1; END;`); err != nil {
		panic(err)
	}
	return db
}

func stateOf(db *sql.DB) notify.State {
	s, err := notify.ReadState(context.Background(), db)
	if err != nil {
		panic(err)
	}
	return s
}

func TestTheStateOfACopy(t *testing.T) {
	db := aCopy()
	defer db.Close()
	e, err := save(t.Context(), db, "film-1", 90, false)
	noError(t, err)
	equal(t, e, notify.Edits{Site: 5077331094372291473, From: 41, Through: 42})
	_, err = db.Exec("DROP TABLE liken_state")
	noError(t, err)
	_, err = notify.ReadState(t.Context(), db)
	contains(t, err, "reading liken_state: ")
}

func noError(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t testing.TB, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func contains(t testing.TB, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("got the error %v, want one with %q", err, text)
	}
}

// refusedFor fails unless err is an answer of the agent with the reason.
func refusedFor(t testing.TB, err error, reason string) {
	t.Helper()
	if refused, ok := errors.AsType[*notify.Error](err); !ok || refused.Reason != reason || refused.Message == "" {
		t.Fatalf("got the error %v, want one with the reason %s and a message", err, reason)
	}
}

// in starts f, and gives its error when it ends.
func in(f func() error) <-chan error {
	ended := make(chan error, 1)
	go func() { ended <- f() }()
	return ended
}

// inABubble runs a case with a new fake agent.
func inABubble(t *testing.T, run func(t *testing.T, agent *notifytest.Server)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		agent := notifytest.New()
		defer agent.Stop()
		run(t, agent)
	})
}

func TestACallWaitsForAnAgentThatIsAway(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		agent.Stop()
		var dials atomic.Int64
		client := notify.NewWithDial(func(ctx context.Context) (net.Conn, error) {
			dials.Add(1)
			return agent.Dial(ctx)
		})
		ended := in(func() error { return client.Ready(t.Context()) })
		time.Sleep(time.Minute)
		if n := dials.Load(); n < 30 || n > 70 {
			t.Errorf("the client tried %d times in a minute, want about one try in a second", n)
		}
		agent.Start()
		began := time.Now()
		noError(t, <-ended)
		if took := time.Since(began); took > time.Second {
			t.Errorf("the client found the agent after %s", took)
		}
	})
}

func TestTheErrorSaysThatTheAgentWasAway(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		agent.Stop()
		err := agent.Client().Wait(ctx, notify.Edits{Site: 7, From: 41, Through: 42})
		contains(t, err, "waiting for the edits 41 to 42 of the site 7: context deadline exceeded, and the agent was away: ")
		equal(t, errors.Is(err, context.DeadlineExceeded), true)
		equal(t, errors.Is(err, syscall.ECONNREFUSED), true)
	})
}

func TestTheErrorOfAnOpenRequestHasNoOldFailure(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		agent.Hold()
		agent.Stop()
		ended := in(func() error { return agent.Client().CatchUp(ctx) })
		time.Sleep(time.Second)
		agent.Start()
		err := <-ended
		equal(t, err.Error(), "catching up with the other nodes: context deadline exceeded")
	})
}

func TestAPathThatIsTooLongFailsAtOnce(t *testing.T) {
	path := filepath.Join("/"+strings.Repeat("d", 120), "notify.sock")
	err := notify.New(path).Ready(t.Context())
	equal(t, errors.Is(err, syscall.EINVAL), true)
}

// scripted is an agent that sends the text of each connection and closes it.
func scripted(connections ...string) *notify.Client {
	return notify.NewWithDial(func(ctx context.Context) (net.Conn, error) {
		if len(connections) == 0 {
			return nil, syscall.ECONNREFUSED
		}
		text := connections[0]
		connections = connections[1:]
		near, far := net.Pipe()
		go func() {
			defer far.Close()
			go io.Copy(io.Discard, far)
			io.WriteString(far, text)
		}()
		return near, nil
	})
}

func TestTheLinesOfAnAgent(t *testing.T) {
	for _, c := range []struct {
		name        string
		connections []string
		wrong       string // a part of the error
	}{
		{"half a line at the end of a connection is no answer",
			[]string{`{"durable":42,"overwri`, `{"durable":42,"overwritten":[]}` + "\n"}, ""},
		{"lines that the client does not know are skipped",
			[]string{`{"changed":1,"site":"7"}` + "\n" + `{"later":{}}` + "\n" + `{"durable":42,"overwritten":[]}` + "\n"}, ""},
		{"a line that is not JSON ends the call",
			[]string{"durable\n"}, `reading the line "durable\n" of the agent: `},
		{"a count of rows without a name is not silent",
			[]string{`{"durable":42,"overwritten":[],"unnamed":3}` + "\n"}, "overwritten rows without a name: 3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				err := scripted(c.connections...).Wait(t.Context(), notify.Edits{Site: 7, From: 41, Through: 42})
				if c.wrong == "" {
					noError(t, err)
					return
				}
				contains(t, err, c.wrong)
			})
		})
	}
}

func TestTheTextOfAnOverwrittenError(t *testing.T) {
	err := &notify.OverwrittenError{Rows: []notify.Row{{Table: "plays", Key: []string{"film-1"}}}, Unnamed: 2}
	equal(t, err.Error(), `the edits are durable, but not every one is still there: overwritten rows: 1, such as ["film-1"] in the table plays, overwritten rows without a name: 2`)
}

func TestManyWaitsTakeTurns(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		client := agent.Client()
		agent.Hold()
		var ended []<-chan error
		for range 300 {
			e := agent.Commit(1)
			ended = append(ended, in(func() error { return client.Wait(t.Context(), e) }))
		}
		synctest.Wait()
		equal(t, agent.Open(), 32)
		noError(t, client.Ready(t.Context()))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		equal(t, errors.Is(client.Wait(ctx, notify.Edits{}), context.Canceled), true)
		agent.Release()
		for _, e := range ended {
			noError(t, <-e)
		}
	})
}

func TestWaitAllReadsAgainAfterAnotherSite(t *testing.T) {
	gone := errors.New("the row film-1 is gone")
	for _, c := range []struct {
		name   string
		second error // of the second read
	}{
		{"the rows are there", nil},
		{"the rows are gone", gone},
	} {
		t.Run(c.name, func(t *testing.T) {
			inABubble(t, func(t *testing.T, agent *notifytest.Server) {
				first := agent.Commit(1)
				agent.ChangeSite()
				second := agent.Commit(1)
				reads := []func() (notify.State, error){
					func() (notify.State, error) { return notify.State{Site: first.Site, Seq: first.Through}, nil },
					func() (notify.State, error) {
						return notify.State{Site: second.Site, Seq: second.Through}, c.second
					},
				}
				err := agent.Client().WaitAll(t.Context(), func(context.Context) (notify.State, error) {
					read := reads[0]
					reads = reads[1:]
					return read()
				})
				equal(t, err, c.second)
				equal(t, len(reads), 0)
			})
		})
	}
}

// TestWaitAllNamesTheDoubtfulRows has damage while the program waits. The row can
// look right, and an older edit of another node can still replace it.
func TestWaitAllNamesTheDoubtfulRows(t *testing.T) {
	row := notify.Row{Table: "plays", Key: []string{"film-1"}}
	for _, c := range []struct {
		name   string
		damage func(*notifytest.Server)
		want   notify.DoubtfulError
	}{
		{"a row is doubtful", func(s *notifytest.Server) { s.Doubt(row) }, notify.DoubtfulError{Rows: []notify.Row{row}}},
		{"the agent cannot name it", func(s *notifytest.Server) { s.Doubt(notify.Row{}) }, notify.DoubtfulError{Unnamed: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inABubble(t, func(t *testing.T, agent *notifytest.Server) {
				last := agent.Commit(1)
				agent.Hold()
				ended := in(func() error {
					return agent.Client().WaitAll(t.Context(), func(context.Context) (notify.State, error) { return agent.State(), nil })
				})
				synctest.Wait()
				c.damage(agent)
				agent.Release()
				doubtful(t, <-ended, c.want)
				equal(t, agent.State().Site == last.Site, false)
			})
		})
	}
}

// TestWaitAllTellsOfAReplacedRow has a doubtful row that gets the contents of
// another node after the program read it.
func TestWaitAllTellsOfAReplacedRow(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		all := func() error {
			return agent.Client().WaitAll(t.Context(), func(context.Context) (notify.State, error) { return agent.State(), nil })
		}
		agent.Commit(1)
		agent.Doubt(notify.Row{Table: "plays", Key: []string{"film-1"}})
		agent.Hold()
		ended := in(all)
		synctest.Wait()
		agent.Settle()
		agent.Release()
		doubtful(t, <-ended, notify.DoubtfulError{Replaced: true})
		noError(t, all()) // It reads what is there now.
	})
}

// TestAWriteThatChangedNothing has the right contents already, in a doubtful row.
func TestAWriteThatChangedNothing(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		row := notify.Row{Table: "plays", Key: []string{"film-1"}}
		agent.Commit(1)
		agent.Doubt(row)
		doubtful(t, agent.Client().Wait(t.Context(), agent.Commit(0)), notify.DoubtfulError{Rows: []notify.Row{row}})
		noError(t, agent.Client().Wait(t.Context(), agent.Commit(1)))
	})
}

// doubtful wants everything to be durable, and no edit of the program to have lost.
func doubtful(t testing.TB, err error, want notify.DoubtfulError) {
	t.Helper()
	got, ok := errors.AsType[*notify.DoubtfulError](err)
	if !ok {
		t.Fatalf("got %v, want a DoubtfulError", err)
	}
	equal(t, got.Unnamed, want.Unnamed)
	equal(t, got.Replaced, want.Replaced)
	equal(t, slices.EqualFunc(got.Rows, want.Rows, func(a, b notify.Row) bool { return a.Table == b.Table && slices.Equal(a.Key, b.Key) }), true)
	_, overwritten := errors.AsType[*notify.OverwrittenError](err)
	equal(t, overwritten, false)
}

func TestTheTextOfADoubtfulError(t *testing.T) {
	row := notify.Row{Table: "plays", Key: []string{"film-1"}}
	for _, c := range []struct {
		err  notify.DoubtfulError
		want string
	}{
		{notify.DoubtfulError{Rows: []notify.Row{row}}, `everything is durable, but not every row is certain: doubtful rows: 1, such as ["film-1"] in the table plays`},
		{notify.DoubtfulError{Unnamed: 2, Replaced: true}, "everything is durable, but not every row is certain: doubtful rows without a name: 2, a doubtful row was replaced"},
	} {
		equal(t, c.err.Error(), c.want)
	}
}

func TestWaitAllEndsWhenTheFileIsAnotherOne(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		err := agent.Client().WaitAll(t.Context(), func(context.Context) (notify.State, error) {
			return notify.State{Site: 12, Seq: 3}, nil
		})
		refusedFor(t, err, notify.SiteChanged)
	})
}

func TestACopyThatWaitsForASchema(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		agent.NotReady("WaitingForSchema", "Rows of other nodes wait for a schema that has their table and their columns")
		refusedFor(t, agent.Client().Ready(t.Context()), "WaitingForSchema")
		ended := in(func() error { return agent.Client().CatchUp(t.Context()) })
		synctest.Wait()
		equal(t, agent.Open(), 1)
		noError(t, agent.Client().Wait(t.Context(), agent.Commit(1)))
		agent.Ready()
		noError(t, <-ended)
	})
}

func TestASlowReaderGetsOnlyTheLatestChange(t *testing.T) {
	inABubble(t, func(t *testing.T, agent *notifytest.Server) {
		enough := errors.New("the test has enough")
		var heard []int64
		err := agent.Client().Follow(t.Context(), func(s notify.State) error {
			heard = append(heard, s.Seq)
			if s.Seq == 100 {
				return enough
			}
			for range 100 {
				agent.Commit(1)
				synctest.Wait() // so that the client has this line
			}
			return nil
		})
		equal(t, err, enough)
		equal(t, slices.Equal(heard, []int64{0, 100}), true)
	})
}
