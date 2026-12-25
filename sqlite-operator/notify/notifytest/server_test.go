package notifytest_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// The cases that the real agent passes too are in notifyclient_test.go of
// sqlite-operator. These are about what only the fake has.

func TestTheStateOfAFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var site, seq atomic.Int64
		site.Store(7)
		seq.Store(41)
		server := notifytest.NewFor(func() notify.State { return notify.State{Site: site.Load(), Seq: seq.Load()} })
		defer server.Stop()
		client := server.Client()

		// A wait sees the present counter, also when nobody called Changed.
		edits := notify.Edits{Site: 7, From: 41, Through: 42}
		if refused, ok := errors.AsType[*notify.Error](client.Wait(t.Context(), edits)); !ok || refused.Reason != "InvalidRequest" {
			t.Fatalf("got %v for edits that the file does not have, want InvalidRequest", refused)
		}
		seq.Store(42)
		if err := client.Wait(t.Context(), edits); err != nil {
			t.Fatal(err)
		}

		// A new site in the file ends an open wait.
		server.Hold()
		ended := make(chan error, 1)
		go func() { ended <- client.Wait(t.Context(), edits) }()
		synctest.Wait()
		if n := server.Open(); n != 1 {
			t.Fatalf("%d requests are open, want 1", n)
		}
		site.Store(8)
		server.Changed()
		if refused, ok := errors.AsType[*notify.Error](<-ended); !ok || refused.Reason != notify.SiteChanged {
			t.Fatalf("got %v, want SiteChanged", refused)
		}
	})
}

func TestAServerOfAFileMakesNoEdits(t *testing.T) {
	server := notifytest.NewFor(func() notify.State { return notify.State{Site: 7} })
	for name, call := range map[string]func(){
		"Commit":     func() { server.Commit(1) },
		"ChangeSite": server.ChangeSite,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("the call did nothing and said nothing")
				}
			}()
			call()
		})
	}
}

// TestOverwrittenEdits has two rows in one transaction, and one of them lost
// twice. The third edit lost too, and the agent cannot name its row.
func TestOverwrittenEdits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := notifytest.New()
		defer server.Stop()
		before, edits, after := server.Commit(1), server.Commit(3), server.Commit(1)
		row := notify.Row{Table: "plays", Key: []string{"film-1"}}
		server.Overwrite(edits.From+1, row)
		server.Overwrite(edits.Through, row)
		server.Overwrite(edits.From+2, notify.Row{})
		for _, c := range []struct {
			edits         notify.Edits
			rows, unnamed int
		}{{before, 0, 0}, {edits, 1, 1}, {after, 0, 0}} {
			lost := &notify.OverwrittenError{}
			errors.As(server.Client().Wait(t.Context(), c.edits), &lost)
			if len(lost.Rows) != c.rows || lost.Unnamed != c.unnamed {
				t.Errorf("the wait for %+v gives %+v, want %d rows and %d without a name", c.edits, *lost, c.rows, c.unnamed)
			}
		}
	})
}

func TestADialAfterTheEndOfItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := notifytest.New().Dial(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want %v", err, context.Canceled)
	}
}
