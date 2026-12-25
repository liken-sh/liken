// Package notify is the client of notify.sock, the socket that is next to
// database.sqlite in the volume of a Database. Through it, a program learns
// from the agent of its node when its edits are safe, when its copy has the
// edits of the other nodes, and when the copy changed.
//
// A program that has to know that a write is safe calls [ReadState] before
// and after its edits, in their transaction, and gives both counters to
// [Client.Wait] after the commit.
//
// No call has a deadline of its own. While too few nodes are in reach, or
// while the agent is away, a call goes on until its context ends. When the
// agent restarts, a call connects again and repeats its request.
//
// The package imports only the standard library. The package notifytest has
// a fake agent for the tests of a program.
package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
)

// maxWaits is how many waits of one Client the agent has at a time. The
// agent takes 256 connections for each copy, from all programs of the node that
// use it. While a node is away, every write of a busy program can be waiting.
const maxWaits = 32

// Client asks the agent of the node. Any number of goroutines can use it.
// Each open request has a connection of its own, and a Client with no open
// request has none, so there is nothing to close.
type Client struct {
	dial  func(context.Context) (net.Conn, error)
	waits chan struct{}
}

// New returns a client of the socket at path, such as /data/notify.sock. It
// does not connect yet. Linux limits the path to 107 bytes, and with a longer
// one every call fails at once.
func New(path string) *Client {
	return NewWithDial(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	})
}

// NewWithDial returns a client that makes its connections with dial. It is
// for tests.
func NewWithDial(dial func(context.Context) (net.Conn, error)) *Client {
	return &Client{dial: dial, waits: make(chan struct{}, maxWaits)}
}

// State is the row of the table liken_state. Site names the copy, and Seq
// increases with each row that changes in it. Two values of Seq compare only
// when they have the same Site.
type State struct{ Site, Seq int64 }

// ReadState reads the State from the database. The three types *sql.Tx,
// *sql.Conn, and *sql.DB can run the query. To learn the Edits of a
// transaction, run it on the connection of that transaction, which has to
// start with BEGIN IMMEDIATE. Otherwise another program can write between the
// two reads.
func ReadState(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (State, error) {
	var s State
	if err := db.QueryRowContext(ctx, "SELECT site, seq FROM liken_state").Scan(&s.Site, &s.Seq); err != nil {
		return State{}, fmt.Errorf("reading liken_state: %w", err)
	}
	return s, nil
}

// Edits names what one transaction wrote: the edits of the copy Site with a
// counter over From and up to Through. From is the Seq before the first edit,
// and Through is the Seq after the last one.
type Edits struct{ Site, From, Through int64 }

// Wait returns nil when enough durable nodes have the edits on their disks,
// and no edit of another node is known to have replaced one of them. How many
// nodes are enough is spec.durable.copies of the Database. A program cannot
// choose another number.
//
// These errors need a decision of the program:
//
//   - An [OverwrittenError] also means that the edits are durable. Some of
//     them lost to edits of other nodes, or to damage. Read those rows again,
//     and write your contents again if you still want them.
//   - A [DoubtfulError] comes only when From and Through are equal, because the
//     transaction changed nothing. Such a wait is for everything that the copy has.
//     Write your row again if the error names it, or has more than names.
//   - An [Error] with the reason [SiteChanged] means that the agent cannot
//     tell, because the copy has another site now. Read the rows, write them
//     again if you still want them, and wait for the new edits. Do that even
//     when the rows look right, because a repair can have left them doubtful,
//     and an older edit of another node can then replace them.
//   - The error of ctx means that no answer came in time. The edits are in
//     the file of this node, and the agent keeps sending them. Do not write
//     them again.
//
// At most 32 waits of a Client are open at the agent. More of them wait for
// their turn.
func (c *Client) Wait(ctx context.Context, e Edits) error {
	doing := fmt.Sprintf("waiting for the edits %d to %d of the site %d", e.From, e.Through, e.Site)
	select {
	case c.waits <- struct{}{}:
		defer func() { <-c.waits }()
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", doing, ctx.Err())
	}
	type wait struct {
		Site    string `json:"site"` // A JSON number cannot hold it.
		From    int64  `json:"from"`
		Through int64  `json:"through"`
	}
	request := map[string]wait{"wait": {strconv.FormatInt(e.Site, 10), e.From, e.Through}}
	answer, err := c.ask(ctx, doing, request, func(m message) bool { return m.Durable != nil })
	if err != nil {
		return err
	}
	switch named := len(answer.Overwritten) > 0 || answer.Unnamed > 0; {
	case e.From == e.Through && (named || answer.Replaced):
		return fmt.Errorf("%s: %w", doing, &DoubtfulError{answer.Overwritten, answer.Unnamed, answer.Replaced})
	case named:
		return fmt.Errorf("%s: %w", doing, &OverwrittenError{answer.Overwritten, answer.Unnamed})
	}
	return nil
}

// WaitAll returns nil when enough durable nodes have everything that this
// copy had when read ran, and no row of the copy is doubtful. read returns the State
// of the copy, for example from [ReadState]. It is for a program that wrote nothing
// itself, such as a backup or a hook that runs before a shutdown. After an edit, use
// [Client.Wait].
//
// A [DoubtfulError] also means that everything is durable. It names the rows
// whose contents another edit can still replace after damage.
//
// When the copy gets another site, WaitAll calls read again and waits for
// what the copy has then. That can be less than before, because a copy gets
// another site when its file was repaired or restored. So a program that
// needs certain rows looks for them in read, in the transaction that reads
// the State, and returns an error when they are gone. WaitAll returns that
// error as it is.
//
// WaitAll does not say which edits lost to those of other nodes. Only
// [Client.Wait] does.
func (c *Client) WaitAll(ctx context.Context, read func(context.Context) (State, error)) error {
	var changed error
	var before State
	for {
		s, err := read(ctx)
		if err != nil {
			return err
		}
		if changed != nil && s.Site == before.Site {
			// The agent has another file than the program, so asking again
			// would never end.
			return changed
		}
		err = c.Wait(ctx, Edits{Site: s.Site, From: s.Seq, Through: s.Seq})
		if refused, ok := errors.AsType[*Error](err); !ok || refused.Reason != SiteChanged {
			return err
		}
		changed, before = err, s
	}
}

// CatchUp returns nil when this copy has every edit that was durable when the
// program asked, or a later edit that replaced it. It goes on while too few
// durable nodes are in reach, and while their rows have a table or a column
// that this copy does not have yet. The condition CaughtUp of the DatabaseCopy
// says which.
func (c *Client) CatchUp(ctx context.Context) error {
	_, err := c.ask(ctx, "catching up with the other nodes", map[string]struct{}{"catchUp": {}}, func(m message) bool { return m.CaughtUp })
	return err
}

// Seal asks for the checksum of each row now, and reports whether every row has one.
// A copy of the file that somebody restores one day can then prove its rows. False means
// that a program held the lock of the database or wrote again, so ask again. Without this
// call, the agent does it about a second after an edit.
func (c *Client) Seal(ctx context.Context) (bool, error) {
	answer, err := c.ask(ctx, "asking for the checksums of the rows", map[string]struct{}{"seal": {}}, func(m message) bool { return m.Sealed != nil })
	return err == nil && *answer.Sealed, err
}

// Ready returns nil when the copy finished its first comparison with the
// other nodes since its file was opened. Otherwise it returns an [Error] with
// the reason, such as Filling or WaitingForSchema. The agent answers at once, but while it is
// away, Ready waits for it like every other call.
func (c *Client) Ready(ctx context.Context) error {
	const doing = "asking whether the copy is ready"
	answer, err := c.ask(ctx, doing, map[string]struct{}{"ready": {}}, func(m message) bool { return m.Ready != nil })
	if err == nil && !*answer.Ready {
		return fmt.Errorf("%s: %w", doing, &Error{answer.Reason, answer.Message})
	}
	return err
}

// ask returns the line that answers the request.
func (c *Client) ask(ctx context.Context, doing string, request any, answers func(message) bool) (message, error) {
	line, err := json.Marshal(request)
	if err != nil {
		return message{}, fmt.Errorf("%s: %w", doing, err)
	}
	var answer message
	err = c.converse(ctx, doing, append(line, '\n'), func(m message) bool {
		answer = m
		return answers(m)
	})
	return answer, err
}
