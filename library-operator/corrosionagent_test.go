package main

// What these tests prove: what the storeCopy of a Corrosion agent says about
// a write and about the copy. The tests of the catalog and of the progress
// store drive its requests.

import (
	"errors"
	"strings"
	"testing"
)

// agentOf is the Corrosion agent behind a store, for a test that reads the
// address or the client that the program gave it.
func agentOf(t *testing.T, held storeCopy) *corrosionAgent {
	t.Helper()
	agent, ok := held.(*corrosionAgent)
	if !ok {
		t.Fatalf("the store is a %T, want a Corrosion agent", held)
	}
	return agent
}

// The answer names the store, so a caller that waits on it by mistake fails
// at once and does not take it for a safe write.
func TestCorrosionCannotTellWhatIsOnOtherMachines(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	store, _ := newSQLiteProgressStore(t)
	_, catalogBehind := catalog.copy.catchUp(t.Context())
	_, storeBehind := store.copy.catchUp(t.Context())
	cases := []struct {
		name string
		err  error
		says string
	}{
		{name: "the catalog has caught up", err: catalogBehind, says: "catalog"},
		{name: "a write to the catalog is safe", err: catalog.copy.waitDurable(t.Context(), writeMade{version: 1}, nil), says: "catalog"},
		{name: "the progress store has caught up", err: storeBehind, says: "progress store"},
		{name: "a write to the progress store is safe", err: store.copy.waitDurable(t.Context(), writeMade{version: 1}, nil),
			says: "progress store"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if !errors.Is(test.err, errCannotTell) || !strings.Contains(test.err.Error(), test.says) {
				t.Errorf("err = %v, want errCannotTell with the name of the store", test.err)
			}
		})
	}
}

// The name of a write covers the edits of all of its transactions, and a
// write that changed nothing names no edit.
func TestAWriteNamesItsEdits(t *testing.T) {
	links := func(count int) []statement {
		statements := make([]statement, count)
		for at := range statements {
			statements[at] = statement{
				sql:    `INSERT INTO franchise_runs (library, franchise, position) VALUES ('media/films', 'a', ?) ON CONFLICT DO NOTHING`,
				params: []any{at},
			}
		}
		return statements
	}
	cases := []struct {
		name  string
		write []statement
		want  writeMade
	}{
		{name: "one transaction", write: links(1),
			want: writeMade{applied: 1, actor: sqliteAgentActor, after: 1, version: 2}},
		{name: "a batch of three transactions", write: links(2*maxBatch + 1),
			want: writeMade{applied: 2*maxBatch + 1, actor: sqliteAgentActor, after: 1, version: 4}},
		{name: "no row changed", write: []statement{{sql: `DELETE FROM franchise_runs WHERE library = 'media/other'`}},
			want: writeMade{actor: sqliteAgentActor}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog, _ := newSQLiteCatalog(t)
			if _, err := catalog.UpsertAliases(t.Context(), []aliasRow{{Library: "media/films", Alias: "tmdb:1"}}); err != nil {
				t.Fatal(err)
			}

			made, err := catalog.applyMade(t.Context(), test.write)

			if err != nil {
				t.Fatal(err)
			}
			if made != test.want {
				t.Errorf("the write = %+v, want %+v", made, test.want)
			}
		})
	}
}
