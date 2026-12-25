package main

// durablewrite.go is the wait of a program that must know that its rows are
// safe on other machines, such as the recorder before it clears a mark. A
// store can answer such a wait with errWriteAgain. The program then writes its
// rows again, and waits for the new edits.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// maxRewrites is how many times a program writes its rows again for one wait.
// The second time is for a deletion: only the answer to the first repeat names
// the deleted rows that the store does not vouch for.
const maxRewrites = 2

// errWriteAgain is what a wait answers when the rows of a write may not stay
// as they were written. The answer itself is a *writeAgainError.
var errWriteAgain = errors.New("the rows have to be written again")

// writeAgainError is an errWriteAgain. With no row and no count, the copy is
// another one now, and the store cannot tell anything about the write.
type writeAgainError struct {
	// The rows of the caller that were damaged or replaced.
	rows []storeRow
	// Whether the store has more of them than it names. Any row can be one.
	counted bool
}

func (e *writeAgainError) Is(target error) bool { return target == errWriteAgain }

// Error names the tables and never a key, because the key of a row can be a
// path, a title's id, or a person, and errors go to the log.
func (e *writeAgainError) Error() string {
	counts := map[string]int{}
	for _, row := range e.rows {
		counts[row.table]++
	}
	var parts []string
	for table, count := range counts {
		parts = append(parts, fmt.Sprintf("%d of %s", count, table))
	}
	slices.Sort(parts)
	if e.counted {
		parts = append(parts, "rows that the store does not name")
	}
	if len(parts) == 0 {
		return "the copy of the store is another one now, so " + errWriteAgain.Error()
	}
	return "damage or another machine replaced rows, so " + errWriteAgain.Error() + ": " + strings.Join(parts, ", ")
}

// doubtedRows is what a store says about rows when everything that a wait
// asked for is safe: the rows that lost to another machine, or that were
// damaged. For a write that changed nothing, they can be of any program.
type doubtedRows struct {
	rows []storeRow
	// How many more rows there are without a name.
	unnamed int
	// Whether a damaged row, which nobody can name any more, got the contents
	// of another machine.
	replaced bool
}

// about is the answer to the program whose rows are own: nil, or a
// *writeAgainError.
func (d doubtedRows) about(own func(storeRow) bool) error {
	again := &writeAgainError{counted: d.unnamed > 0 || d.replaced}
	for _, row := range d.rows {
		if own(row) {
			again.rows = append(again.rows, row)
		}
	}
	if len(again.rows) == 0 && !again.counted {
		return nil
	}
	return again
}

// rewrite is how a program writes its rows again.
type rewrite struct {
	// again runs in place of the first transaction. It decides anew which of
	// its contents the program still wants, and it writes those also where the
	// row has them already: that changes nothing in a sound row, and in a
	// damaged one it makes the contents an edit that no older one replaces. A
	// row that has to stay deleted needs an insert before its delete for the
	// same reason. named has the rows of the program that the store named.
	again func(ctx context.Context, named []storeRow) (writeMade, error)
	// own says whether a row is one of those that the program answers for.
	own func(storeRow) bool
}

// untilDurable returns nil once the rows of a write are safe on other
// machines. made is what the first transaction left behind. All repeats share
// the deadline of the context. After maxRewrites, it returns the errWriteAgain
// that the store still answers.
func untilDurable(ctx context.Context, store storeCopy, made writeMade, w rewrite) error {
	for repeats := 0; ; repeats++ {
		err := waitForRows(ctx, store, made, w.own)
		doubted, ok := errors.AsType[*writeAgainError](err)
		if !ok {
			return err
		}
		// This repeat found every row sound and as the program wants it. So the
		// rows without a name are those of others.
		if repeats > 0 && !made.changed() && len(doubted.rows) == 0 && doubted.counted {
			return nil
		}
		if repeats == maxRewrites {
			return err
		}
		if made, err = w.again(ctx, doubted.rows); err != nil {
			return err
		}
	}
}

// waitForRows waits for the edits of a write, which says whether one of them
// lost, and then for everything that the copy held. A row that had its
// contents already made no edit, and the earlier edit that wrote it may not
// be safe yet.
func waitForRows(ctx context.Context, store storeCopy, made writeMade, own func(storeRow) bool) error {
	if made.changed() {
		if err := store.waitDurable(ctx, made, own); err != nil {
			return err
		}
	}
	return store.waitDurable(ctx, made.unchanged(), own)
}
