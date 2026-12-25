package main

// storecopy.go is the line between the rows of a store and the program that
// keeps them. The catalog and the progress store each have many copies, and
// a container reads and writes one of them through this interface. Above it
// are the tables and what they mean. Below it is how the statements reach
// the copy: over HTTP to a Corrosion agent (corrosionagent.go), or in the file
// that sqlite-operator keeps on this machine (storefile.go).

import (
	"context"
	"errors"
	"strconv"
)

// storeCopy is the one copy of a store that this container uses. No call has
// a deadline of its own beside its context's.
type storeCopy interface {
	// apply runs the statements in one transaction, so a failure leaves none
	// of them in the copy.
	apply(ctx context.Context, statements []statement) (writeMade, error)

	// query runs one read and calls row for each row of its answer. An error
	// of row ends the read and is the answer. columns gets the names of the
	// columns before the first row, and is nil for a caller that reads its
	// cells by position. The cells hold what cells.go reads.
	//
	// The cursor names the state of the copy that the read saw, for a later
	// follow.
	query(ctx context.Context, read statement, columns func(names []string), row func(cells []any) error) (cursor, error)

	// follow calls opened once it follows a table, and changed after each
	// change of the table past the cursor. Several changes can be one call.
	// It says nothing of what changed, so the caller reads the table again.
	// It returns when the context ends or when it cannot follow any more, and
	// a caller that follows again gives the cursor of its last read.
	follow(ctx context.Context, table string, since cursor, opened, changed func()) error

	// subscribe calls row for each row of a read's answer, then ready, and
	// then row for each change of that answer. A row that left the answer
	// arrives with its last cells and deleted set. The columns can be more
	// than the read names, so a caller reads its cells by name.
	subscribe(ctx context.Context, read statement, ready func(), row func(columns []string, cells []any, deleted bool)) error

	// catchUp returns once this copy has every edit that was safe on other
	// machines at the time of the call, and says which copy that is. A store
	// that cannot tell answers errCannotTell at once.
	catchUp(ctx context.Context) (cursor, error)

	// waitDurable returns once the edits of a write are safe on other
	// machines. For a write that changed nothing, it waits for everything that
	// this copy held at that time: a statement that found its row already
	// written changed nothing, and the edit that wrote the row may not be safe
	// yet.
	//
	// An errWriteAgain says that the caller's rows may not stay as the caller
	// wrote them: the copy is another one now, or a row was damaged or lost to
	// another machine. The caller then writes its rows again, also those that
	// look right (rewrite). own says which rows are the caller's, because the
	// store can also name rows that this write has nothing to do with, and
	// those are no reason for an error. A store that cannot tell answers
	// errCannotTell at once. The error of the context means that no answer
	// came in time. The edits are in this copy then, and the store goes on
	// sending them.
	waitDurable(ctx context.Context, made writeMade, own func(storeRow) bool) error
}

// errCannotTell is the answer of a store that has no way to know what
// catchUp or waitDurable asks. It says nothing about the rows.
var errCannotTell = errors.New("this store cannot tell")

// statement is one SQL statement and its bound parameters. Every value is a
// parameter and never concatenated into the SQL, so a title with a quote in it
// is data and not syntax.
type statement struct {
	sql    string
	params []any
}

// writeMade is what one write left behind: how many rows the statements
// changed, and the name of its edits. The copy that made them is the actor,
// and the edits are those that this copy counted past after and up to
// version. The two are equal for a write that changed nothing.
type writeMade struct {
	applied int
	actor   string
	after   int64
	version int64
}

func (w writeMade) changed() bool { return w.version > w.after }

// unchanged names everything that the copy held at the end of this write.
func (w writeMade) unchanged() writeMade {
	return writeMade{actor: w.actor, after: w.version, version: w.version}
}

// and joins the write that followed this one, so a batch of several
// transactions has one name. The name also covers what others wrote into the
// same copy in between, which only makes a wait longer. It keeps the first
// copy, so when the copy became another one in between, a wait for the batch
// says so.
func (w writeMade) and(next writeMade) writeMade {
	joined := w
	if w.actor == "" {
		joined = next
	}
	joined.applied = w.applied + next.applied
	joined.version = max(w.version, next.version)
	switch {
	case w.changed():
		joined.after = w.after
	case next.changed():
		joined.after = next.after
	default:
		joined.after = joined.version
	}
	return joined
}

// cursor is a state of one copy: the copy, and how many changes it had
// counted. The zero cursor is the state before every change.
//
// A store without cursors, as Corrosion is, answers the zero cursor and
// ignores the one it gets. It does not report a change that was made while
// nobody followed, so a caller reads the table again each time it follows.
type cursor struct {
	site int64
	seq  int64
}

// unchanged is the name of a write that changed nothing because of what a
// read at this cursor saw.
func (c cursor) unchanged() writeMade {
	if c == (cursor{}) {
		return writeMade{}
	}
	return writeMade{actor: strconv.FormatInt(c.site, 10), after: c.seq, version: c.seq}
}

// storeRow names one row by its table and its primary key. The values of the
// key are texts, in the order of the key.
type storeRow struct {
	table string
	key   []string
}
