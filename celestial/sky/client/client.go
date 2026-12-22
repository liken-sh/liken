// Package client asks a sky server about positions and times in the sky.
//
// The server runs beside its client in the same pod and listens on a Unix
// socket in a volume that both mount:
//
//	sky := client.New(client.Socket("/run/sky/sky.sock"))
//	answer, err := sky.Night(ctx, client.NightQuestion{Time: time.Now(), Site: site})
//
// The README of the sky component documents each question and its limits.
// clienttest has a fake server for a test.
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
// answer before the context's deadline, it failed, or its answer has no
// value for a field. The same question can have an answer later.
var ErrNoAnswer = errors.New("sky gave no answer")

// RefusedError is the error of a question that the server refused. The
// same question is refused each time.
type RefusedError struct {
	// Question is the name of the question, such as night.
	Question string
	// Reason is one line that names the field and its value.
	Reason string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("sky refused the question %s: %s", e.Question, e.Reason)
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

// Client asks a server questions. It is safe for concurrent use.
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
const host = "http://sky/"

// largestAnswer is over the size of an answer about the most targets, in
// bytes.
const largestAnswer = 1 << 20

// Ready returns nil when the server is ready to answer questions.
func (c *Client) Ready(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"ready", nil)
	if err != nil {
		return err
	}
	_, err = c.send(request, "ready")
	return err
}

// ask sends a question and reads its answer.
func ask[Answer any](ctx context.Context, c *Client, name string, question any) (Answer, error) {
	var answer, none Answer
	body, err := json.Marshal(question)
	if err != nil {
		// JSON has no NaN and no infinity, and no year after 9999, so the
		// question can't reach the server that would refuse it.
		return none, &RefusedError{Question: name, Reason: err.Error()}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, host+name, bytes.NewReader(body))
	if err != nil {
		return none, err
	}
	request.Header.Set("Content-Type", "application/json")
	text, err := c.send(request, name)
	if err != nil {
		return none, err
	}
	field, err := missing(text, reflect.TypeFor[Answer]())
	if err == nil {
		err = json.Unmarshal(text, &answer)
	}
	if err != nil {
		return none, noAnswer(name, "reading the answer: %w", err)
	}
	if field != "" {
		return none, noAnswer(name, "the answer has no %s, so the server can be of another version than this client", field)
	}
	return answer, nil
}

// send returns the body of the response to a request.
func (c *Client) send(request *http.Request, name string) ([]byte, error) {
	response, err := c.http.Do(request)
	if err != nil {
		return nil, failed(request.Context(), name, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, largestAnswer))
	if err != nil {
		return nil, failed(request.Context(), name, err)
	}
	line := strings.TrimSpace(string(body))
	switch {
	case response.StatusCode < 300:
		return body, nil
	case response.StatusCode >= 400 && response.StatusCode < 500:
		return nil, &RefusedError{Question: name, Reason: line}
	}
	return nil, noAnswer(name, "%s: %s", response.Status, line)
}

// failed wraps the error of a request that got no response. A caller that
// ended its own context knows why there is no answer, and it says nothing
// about the server. A deadline does.
func failed(ctx context.Context, name string, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("asking sky the question %s: %w", name, context.Cause(ctx))
	}
	return noAnswer(name, "%w", err)
}

func noAnswer(name, format string, args ...any) error {
	return fmt.Errorf("%w to the question %s: %w", ErrNoAnswer, name, fmt.Errorf(format, args...))
}
