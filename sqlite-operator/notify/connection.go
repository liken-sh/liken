package notify

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"
)

// The pauses before the first and the later tries to connect again.
const (
	firstPause = 50 * time.Millisecond
	lastPause  = time.Second
)

// message is any line of the agent. Which fields are there says which line
// it is.
type message struct {
	Changed     *int64 `json:"changed"`
	Site        string `json:"site"`
	Durable     *int64 `json:"durable"`
	Overwritten []Row  `json:"overwritten"`
	Unnamed     int    `json:"unnamed"`
	Replaced    bool   `json:"replaced"`
	Ready       *bool  `json:"ready"`
	CaughtUp    bool   `json:"caughtUp"`
	Sealed      *bool  `json:"sealed"`
	Reason      string `json:"reason"`
	Message     string `json:"message"`
	Error       *Error `json:"error"`
}

// converse sends the request, if there is one, and gives each line of the
// agent to hear until hear returns true. When the connection ends before
// that, it starts again with another one. doing starts the text of each error.
//
// The request has the connection for itself, so it needs no id, and every
// answer and error on the connection belongs to it. Only the end of the
// connection takes a request back.
func (c *Client) converse(ctx context.Context, doing string, request []byte, hear func(message) bool) error {
	pause := firstPause
	var away error // why there is no connection
	for {
		began := time.Now()
		conn, err := c.dial(ctx)
		// The path is too long for a socket, and no later try changes that.
		done := errors.Is(err, syscall.EINVAL)
		if err == nil {
			away = nil
			done, err = talk(ctx, conn, request, hear)
		}
		switch {
		case done && err != nil:
			return fmt.Errorf("%s: %w", doing, err)
		case done:
			return nil
		case ctx.Err() != nil && away != nil:
			return fmt.Errorf("%s: %w, and the agent was away: %w", doing, ctx.Err(), away)
		case ctx.Err() != nil:
			return fmt.Errorf("%s: %w", doing, ctx.Err())
		}
		away = err
		if time.Since(began) > lastPause {
			pause = firstPause
		}
		// Nothing says when the agent accepts connections again. inotify
		// reports the new socket before the agent listens on it. So this
		// tries again after a pause, and only while the agent is away.
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		pause = min(2*pause, lastPause)
	}
}

// talk has one connection until hear returns true, the agent refuses the
// request, or the connection ends. Only after the last one another connection
// can help, and then done is false.
func talk(ctx context.Context, conn net.Conn, request []byte, hear func(message) bool) (done bool, err error) {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		// The agent can refuse the connection without reading anything, so
		// the refusal is read meanwhile. A write fails only when the agent
		// closed the connection, and then the read ends too.
		if len(request) > 0 {
			conn.Write(request)
		}
	}()
	defer func() {
		conn.Close()
		<-sent
	}()
	in := bufio.NewReader(conn)
	for {
		line, err := in.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return false, errors.New("the agent closed the connection")
		}
		if err != nil {
			return false, err
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			return true, fmt.Errorf("reading the line %.200q of the agent: %w", line, err)
		}
		if m.Error != nil {
			return true, m.Error
		}
		if hear(m) {
			return true, nil
		}
	}
}
