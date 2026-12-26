package main

// What these tests prove: which answers of a store make a program write its
// rows again, how often it does that, and what it waits for.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// waitAnswer is what a store answers to one wait of a program whose rows are
// own.
type waitAnswer func(own func(storeRow) bool) error

// siteChanged is the answer of a copy that is another one than the copy that
// made the write.
func siteChanged(func(storeRow) bool) error { return &writeAgainError{} }

// errStopped is an answer that says nothing of the rows.
var errStopped = errors.New("the agent stopped")

func stopped(func(storeRow) bool) error { return errStopped }

func allSafe(func(storeRow) bool) error { return nil }

func doubts(rows ...storeRow) waitAnswer {
	return doubtedRows{rows: rows}.about
}

// answeringCopy is a copy whose waits get the answers of the test, in order,
// and then the last one again.
type answeringCopy struct {
	storeCopy
	answers []waitAnswer
	waits   []writeMade
	edits   int64
}

// apply gives the write a name, which the fake agent of the progress store
// does not.
func (c *answeringCopy) apply(ctx context.Context, statements []statement) (writeMade, error) {
	made, err := c.storeCopy.apply(ctx, statements)
	named := writeMade{applied: made.applied, actor: "copy-a", after: c.edits, version: c.edits + int64(made.applied)}
	c.edits = named.version
	return named, err
}

func (c *answeringCopy) waitDurable(ctx context.Context, made writeMade, own func(storeRow) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.waits = append(c.waits, made)
	return c.answers[min(len(c.waits), len(c.answers))-1](own)
}

var ownRow = storeRow{table: "plays", key: []string{"play-1"}}

func isOwnRow(row storeRow) bool {
	return row.table == ownRow.table && slices.Equal(row.key, ownRow.key)
}

func TestAProgramAnswersOnlyForItsOwnRows(t *testing.T) {
	other := storeRow{table: "plays", key: []string{"play-2"}}
	cases := []struct {
		name  string
		held  doubtedRows
		again bool
		rows  int
	}{
		{name: "no row"},
		{name: "rows of others", held: doubtedRows{rows: []storeRow{other, {table: "play_people", key: []string{"play-1", "person-a"}}}}},
		{name: "one of its own among others", held: doubtedRows{rows: []storeRow{other, ownRow}}, again: true, rows: 1},
		{name: "rows without a name", held: doubtedRows{rows: []storeRow{other}, unnamed: 3}, again: true},
		{name: "a replaced row that nobody can name", held: doubtedRows{replaced: true}, again: true},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			err := each.held.about(isOwnRow)

			if errors.Is(err, errWriteAgain) != each.again {
				t.Fatalf("the answer is %v, want the rows written again: %v", err, each.again)
			}
			if doubted, _ := errors.AsType[*writeAgainError](err); each.again && len(doubted.rows) != each.rows {
				t.Errorf("the answer names %d rows, want %d", len(doubted.rows), each.rows)
			}
		})
	}
}

// A key can be a path, a title's id, or a person, and an error goes to the
// log.
func TestAWriteAgainErrorNamesItsTablesAndNoKey(t *testing.T) {
	err := &writeAgainError{counted: true, rows: []storeRow{
		{table: "plays", key: []string{"play-1"}},
		{table: "play_people", key: []string{"play-1", "person-a"}},
		{table: "plays", key: []string{"play-2"}},
	}}

	got := err.Error()

	if want := "1 of play_people, 2 of plays, rows that the store does not name"; !strings.HasSuffix(got, want) {
		t.Errorf("the error says %q, want it to end with %q", got, want)
	}
	if strings.Contains(got, "play-") || strings.Contains(got, "person-a") {
		t.Errorf("the error names a key: %q", got)
	}
}

// In each case, the first transaction and every repeat leave a write that
// changed a row or not, and one wait gets one answer.
func TestAProgramWritesItsRowsAgain(t *testing.T) {
	changed := writeMade{applied: 1, actor: "copy-a", after: 4, version: 5}
	unchanged := writeMade{actor: "copy-a", after: 9, version: 9}
	unnamed := doubtedRows{unnamed: 1}.about
	cases := []struct {
		name    string
		first   writeMade
		repeat  writeMade
		answers []waitAnswer
		waits   []writeMade
		repeats int
		want    error
	}{
		{name: "everything is safe", first: unchanged, answers: []waitAnswer{allSafe}, waits: []writeMade{unchanged}},
		{name: "a write that changed a row waits for its edits and for everything", first: changed,
			answers: []waitAnswer{allSafe}, waits: []writeMade{changed, changed.unchanged()}},
		{name: "a row of another program", first: unchanged, answers: []waitAnswer{doubts(storeRow{table: "plays", key: []string{"play-2"}})},
			waits: []writeMade{unchanged}},
		{name: "an agent that stopped", first: changed, answers: []waitAnswer{stopped},
			waits: []writeMade{changed}, want: errStopped},
		{name: "another copy, once", first: changed, repeat: unchanged, answers: []waitAnswer{siteChanged, allSafe},
			waits: []writeMade{changed, unchanged}, repeats: 1},
		{name: "an own row, once", first: unchanged, repeat: changed, answers: []waitAnswer{doubts(ownRow), allSafe},
			waits: []writeMade{unchanged, changed, changed.unchanged()}, repeats: 1},
		{name: "rows without a name, and the repeat finds its rows sound", first: unchanged, repeat: unchanged,
			answers: []waitAnswer{unnamed}, waits: []writeMade{unchanged, unchanged}, repeats: 1},
		{name: "rows without a name, and the repeat writes a row each time", first: unchanged, repeat: changed,
			answers: []waitAnswer{unnamed}, waits: []writeMade{unchanged, changed, changed}, repeats: 2, want: errWriteAgain},
		{name: "another copy each time", first: unchanged, repeat: unchanged, answers: []waitAnswer{siteChanged},
			waits: []writeMade{unchanged, unchanged, unchanged}, repeats: 2, want: errWriteAgain},
		{name: "an own row each time", first: unchanged, repeat: unchanged, answers: []waitAnswer{doubts(ownRow)},
			waits: []writeMade{unchanged, unchanged, unchanged}, repeats: 2, want: errWriteAgain},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			store := &answeringCopy{answers: each.answers}
			repeats := 0

			err := untilDurable(t.Context(), store, each.first, rewrite{own: isOwnRow,
				again: func(context.Context, []storeRow) (writeMade, error) { repeats++; return each.repeat, nil }})

			if !errors.Is(err, each.want) {
				t.Errorf("the wait answered %v, want %v", err, each.want)
			}
			if repeats != each.repeats {
				t.Errorf("the rows were written again %d times, want %d", repeats, each.repeats)
			}
			if !slices.Equal(store.waits, each.waits) {
				t.Errorf("the waits were for %+v, want %+v", store.waits, each.waits)
			}
		})
	}
}

func TestTheRepeatGetsTheRowsThatTheStoreNamed(t *testing.T) {
	store := &answeringCopy{answers: []waitAnswer{doubts(storeRow{table: "plays", key: []string{"play-2"}}, ownRow), allSafe}}
	var got []storeRow

	err := untilDurable(t.Context(), store, writeMade{}, rewrite{own: isOwnRow,
		again: func(_ context.Context, named []storeRow) (writeMade, error) { got = named; return writeMade{}, nil }})

	if err != nil || len(got) != 1 || !isOwnRow(got[0]) {
		t.Errorf("the repeat got %v and the wait %v, want the program's own row and no error", got, err)
	}
}

func TestARepeatThatFailsEndsTheWait(t *testing.T) {
	store := &answeringCopy{answers: []waitAnswer{siteChanged}}
	refused := errors.New("the store refused the write")

	err := untilDurable(t.Context(), store, writeMade{}, rewrite{own: isOwnRow,
		again: func(context.Context, []storeRow) (writeMade, error) { return writeMade{}, refused }})

	if !errors.Is(err, refused) || len(store.waits) != 1 {
		t.Errorf("the wait answered %v after %d waits, want the error of the write after 1", err, len(store.waits))
	}
}

// A store that answers late uses up the time of the repeats too.
func TestAllRepeatsShareOneDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := func(own func(storeRow) bool) error { time.Sleep(20 * time.Second); return siteChanged(own) }
		store := &answeringCopy{answers: []waitAnswer{slow}}
		ctx, done := context.WithTimeout(t.Context(), 30*time.Second)
		defer done()

		err := untilDurable(ctx, store, writeMade{}, rewrite{own: isOwnRow,
			again: func(context.Context, []storeRow) (writeMade, error) { return writeMade{}, nil }})

		if !errors.Is(err, context.DeadlineExceeded) || len(store.waits) != 2 {
			t.Errorf("the wait answered %v after %d waits, want the end of the deadline after 2", err, len(store.waits))
		}
	})
}
