// Package reads is the protocol between the kubectl plugin and the
// subcommand "read" of the operator's binary, which the plugin starts in a
// pod with pods/exec.
//
// The plugin writes one Request to the standard input and leaves it open. The
// end of the input tells the subcommand that nobody waits for the answer. The
// answer comes on the standard output:
//
//   - Query: one Line with the columns, one for each row, and one with End.
//   - Backup: one Line with the size, the bytes of the file, and one Line
//     with End.
//
// An error comes on the standard error, with an exit status other than 0. An
// answer without End is not complete, whatever the exit status says, because
// a connection that breaks gives none.
package reads

import (
	"encoding/json"
	"time"
)

// Command is what the plugin starts. It has no arguments of its own, because
// the audit log of the API server records them, and a statement can be
// private.
var Command = []string{"/sqlite-operator", "read"}

// CatchUpFor is how long a read waits for the edits of the other nodes.
const CatchUpFor = time.Minute

// SealFor is how long a backup waits for the checksums of the last edits.
const SealFor = 3 * time.Second

// MaxRequest is how many bytes a Request can have.
const MaxRequest = 1 << 20

// Request asks for a Query or a Backup, and not for both.
type Request struct {
	// UID is the Database whose copy the agent's pod reads. A keeper has
	// only one copy, and its request has no UID.
	UID string `json:"uid,omitempty"`
	// CatchUp waits first until the copy has every edit that was durable at
	// the time of the request.
	CatchUp bool   `json:"catchUp,omitempty"`
	Query   string `json:"query,omitempty"`
	Backup  bool   `json:"backup,omitempty"`
}

// Line is one line of an answer. It has one of the fields.
type Line struct {
	Columns []string          `json:"columns,omitempty"`
	Row     []json.RawMessage `json:"row,omitempty"` // each from Value
	Size    int64             `json:"size,omitempty"`
	// Unsealed comes with Size: how many of the last edits have no checksum yet.
	Unsealed int64 `json:"unsealed,omitempty"`
	End      *End  `json:"end,omitempty"`
}

// End is the last line of a complete answer.
type End struct {
	Rows int64 `json:"rows"`
	// SHA256 is the checksum of a backup, in hexadecimal.
	SHA256 string `json:"sha256,omitempty"`
}
