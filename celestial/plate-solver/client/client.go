// Package client asks a plate-solver server for the stars of a frame, and
// for where a list of stars points.
//
// The server runs beside its client in the same pod and listens on a Unix
// socket in a volume that both mount:
//
//	solver := client.New(client.Socket("/run/plate-solver/plate-solver.sock"))
//	found, err := solver.Stars(ctx, client.StarsQuestion{Frame: "m31/0001.fits"})
//	answer, err := solver.Solve(ctx, client.SolveQuestion{Stars: found.Stars, ...})
//
// A solve that matches nothing is an answer whose Solution is nil, and no
// error. The README of the plate-solver component documents each question
// and its limits. clienttest has a fake server for a test.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
)

// ErrNoAnswer is in the chain of an error when a question that may be
// right has no answer: the server isn't there, it went away, it didn't
// answer before the context's deadline, it failed, or its answer doesn't
// have every field that this package knows. The same question can have an
// answer later.
var ErrNoAnswer = errors.New("plate-solver gave no answer")

// ErrUnfinishedFrame is in the chain of an error, beside ErrNoAnswer, when
// the file is only the start of a frame. A program may still write it, so
// ask again when the file changes. The error of a file that was cut short
// for good is the same.
var ErrUnfinishedFrame = errors.New("the frame is not complete")

// RefusedError is the error of a question that the server refused. The
// same question is refused each time.
type RefusedError struct {
	// Question is the name of the question, such as solve.
	Question string
	// Reason is one line that names the field and its value.
	Reason string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("plate-solver refused the question %s: %s", e.Question, e.Reason)
}

// Dial opens a connection to a server.
type Dial func(ctx context.Context) (net.Conn, error)

// Socket returns a Dial for the Unix socket at a path.
func Socket(path string) Dial {
	return func(ctx context.Context) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", path)
	}
}

// Client asks a server questions. It is safe for concurrent use. The
// server answers one question at a time, and the others wait for their
// turn. The end of a question's context ends its work in the server.
type Client struct {
	http *http.Client
}

// New returns a client that reaches its server through dial.
//
// The client opens a connection for each question. That costs little on a
// Unix socket, and no goroutine waits on an idle connection when a
// synctest bubble ends.
func New(dial Dial) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}}}
}

// host is in the URL of each request because HTTP needs one. Nothing
// resolves it.
const host = "http://plate-solver/"

// largestAnswer is over the size of an answer with the most stars, in
// bytes.
const largestAnswer = 1 << 20

// ask sends a question and reads its answer.
func ask[Answer any](ctx context.Context, c *Client, name string, question any) (Answer, error) {
	var none Answer
	body, err := json.Marshal(question)
	if err != nil {
		// JSON has no NaN and no infinity, and no year after 9999, so the
		// question can't reach the server that would refuse it.
		return none, &RefusedError{Question: name, Reason: err.Error()}
	}
	return send[Answer](ctx, c, http.MethodPost, name, body)
}

// send sends a request and reads the JSON of its response.
func send[Answer any](ctx context.Context, c *Client, method, name string, question []byte) (Answer, error) {
	var answer, none Answer
	request, err := http.NewRequestWithContext(ctx, method, host+name, bytes.NewReader(question))
	if err != nil {
		return none, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return none, failed(ctx, name, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, largestAnswer))
	if err != nil {
		return none, failed(ctx, name, err)
	}
	line := strings.TrimSpace(string(body))
	switch {
	case response.StatusCode == http.StatusConflict:
		return none, noAnswer(name, "%w: %s", ErrUnfinishedFrame, line)
	case response.StatusCode >= 500 || response.StatusCode == http.StatusRequestTimeout:
		return none, noAnswer(name, "%s: %s", response.Status, line)
	case response.StatusCode >= 400:
		return none, &RefusedError{Question: name, Reason: line}
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return none, noAnswer(name, "reading the answer: %w", err)
	}
	field, err := missing(body, reflect.TypeFor[Answer]())
	if err != nil {
		return none, noAnswer(name, "reading the answer: %w", err)
	}
	if field != "" {
		return none, noAnswer(name, "the answer has no %s, so the server can be of another version than this client", field)
	}
	return answer, nil
}

// failed wraps the error of a request that got no response. A caller that
// ended its own context knows why there is no answer, and it says nothing
// about the server. A deadline does.
func failed(ctx context.Context, name string, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("asking plate-solver the question %s: %w", name, context.Cause(ctx))
	}
	return noAnswer(name, "%w", err)
}

func noAnswer(name, format string, args ...any) error {
	return fmt.Errorf("%w to the question %s: %w", ErrNoAnswer, name, fmt.Errorf(format, args...))
}
