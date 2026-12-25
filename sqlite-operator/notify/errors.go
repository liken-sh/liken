package notify

import (
	"fmt"
	"strings"
)

// SiteChanged is the reason of an [Error] when the copy has another site than
// the edits of a wait, so the counters could name other edits. The manual
// lists the other reasons, in the reference page of notify.sock.
const SiteChanged = "SiteChanged"

// Error is an answer of the agent that says no: it refuses the request, or
// the copy is not ready. Every call returns it as a
// *Error inside another error, for errors.As and errors.AsType.
type Error struct {
	Reason  string `json:"reason"` // one word, for the program
	Message string `json:"message"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("the agent answered %s: %s", e.Reason, e.Message)
}

// OverwrittenError says that the edits of a wait are durable, and that some
// of them lost to edits of other nodes or to damage. Those rows have other
// contents now, or can get them. A program that still wants its contents writes them
// again, also when a row looks right.
//
// The error has what the agent knew at the time of its answer. [Client.Wait] returns
// it as a *OverwrittenError inside another error.
type OverwrittenError struct {
	Rows []Row
	// Unnamed is how many more edits can have lost without a name in Rows,
	// because the answer had no room or the agent does not know the row any
	// more. When it is not 0, read every row of the edits again. Rows can be
	// empty then.
	Unnamed int
}

func (e *OverwrittenError) Error() string {
	return "the edits are durable, but not every one is still there: " + strings.Join(counts("overwritten", e.Rows, e.Unnamed), ", ")
}

// DoubtfulError says that everything is durable, and that the agent does not vouch
// for the contents of some rows. They were damaged on this node. An older edit of
// another node can still replace what the agent found of them, or already did.
//
// A program that needs certain rows reads them, and writes them again, also when they
// look right. A program that wrote nothing, such as a backup or a hook that runs
// before a shutdown, has what it waited for. Any program of any node can have written
// the rows.
//
// [Client.WaitAll] returns it as a *DoubtfulError inside another error. So does
// [Client.Wait] when the transaction changed nothing.
type DoubtfulError struct {
	Rows []Row // the doubtful ones
	// Unnamed is how many more rows are doubtful.
	Unnamed int
	// Replaced is whether a doubtful row got the contents of another node since the
	// program read its State. Nobody can name it any more. After a restart of the
	// agent, it can be true with no need.
	Replaced bool
}

func (e *DoubtfulError) Error() string {
	parts := counts("doubtful", e.Rows, e.Unnamed)
	if e.Replaced {
		parts = append(parts, "a doubtful row was replaced")
	}
	return "everything is durable, but not every row is certain: " + strings.Join(parts, ", ")
}

func counts(kind string, rows []Row, unnamed int) (parts []string) {
	if len(rows) > 0 {
		parts = append(parts, fmt.Sprintf("%s rows: %d, such as %.200q in the table %s", kind, len(rows), rows[0].Key, rows[0].Table))
	}
	if unnamed > 0 {
		parts = append(parts, fmt.Sprintf("%s rows without a name: %d", kind, unnamed))
	}
	return parts
}

// Row names a row by its table and its primary key. Key has the values in the
// order of the key, each as a string, and a blob in hexadecimal.
type Row struct {
	Table string   `json:"table"`
	Key   []string `json:"key"`
}
