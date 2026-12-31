package main

// The recorder's streams of JSON lines. The operator reads GET /state, and
// the screen's control reads it and GET /levels. recorder/README.md
// documents both.

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const maxLine = 64 * 1024

// lineStream is one of the streams of a recorder. The listener, the tuner, and
// the splitter have streams of the same form.
type lineStream struct {
	// program is what an error calls the other end. It is "recorder" when it
	// is empty.
	program   string
	transport http.RoundTripper
	address   string
	path      string
	// silence is how long the stream can go without a line. Every stream
	// repeats its last line when nothing changes, so a silent connection is
	// one whose other end is gone.
	silence time.Duration
	// asks is called before each request, and can be nil.
	asks func()
	// ended is called whenever a connection ends, and can be nil.
	ended func()
	// failed gets the reason for that, and can be nil.
	failed func(error)
}

// follow reads one connection's lines until it ends, and returns why it
// ended. An error of receive ends it.
func (s lineStream) follow(ctx context.Context, receive func(line []byte) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	program := cmp.Or(s.program, "recorder")
	silent := fmt.Errorf("the %s sent nothing for %s", program, s.silence)
	watchdog := time.AfterFunc(s.silence, func() { cancel(silent) })
	defer watchdog.Stop()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s%s", s.address, s.path), nil)
	if err != nil {
		return err
	}
	if s.asks != nil {
		s.asks()
	}
	response, err := s.transport.RoundTrip(request)
	if err != nil {
		return cause(ctx, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the %s answered GET %s with %s", program, s.path, response.Status)
	}
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		if err := receive(lines.Bytes()); err != nil {
			return fmt.Errorf("decoding a line of the %s's %s: %w", program, s.path, err)
		}
		watchdog.Reset(s.silence)
	}
	if err := lines.Err(); err != nil {
		return cause(ctx, err)
	}
	return fmt.Errorf("the %s ended the stream", program)
}

// cause returns why a request failed: the watchdog's reason when it ended
// the request, and otherwise the error.
func cause(ctx context.Context, err error) error {
	if reason := context.Cause(ctx); reason != nil && !errors.Is(reason, context.Canceled) {
		return reason
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("the connection was cut")
	}
	return err
}
