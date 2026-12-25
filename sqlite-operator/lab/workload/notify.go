package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"time"
)

const socket = "/data/notify.sock"

type notice struct {
	Changed     *int64     `json:"changed"`
	Site        string     `json:"site"`
	Durable     *int64     `json:"durable"`
	Overwritten []conflict `json:"overwritten"`
	CaughtUp    bool       `json:"caughtUp"`
	Error       *struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	} `json:"error"`
}

func receive(c net.Conn, handle func(notice) (bool, error)) error {
	sc := bufio.NewScanner(c)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		var msg notice
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
			return err
		}
		done, err := handle(msg)
		if done || err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

func waitReply(c net.Conn, e entry, limit time.Duration) (entry, error) {
	if err := c.SetDeadline(time.Now().Add(limit)); err != nil {
		return e, err
	}
	if _, err := fmt.Fprintf(c, "{\"wait\":{\"site\":\"%d\",\"from\":%d,\"through\":%d}}\n", e.Row.Site, e.From, e.Row.N); err != nil {
		return e, err
	}
	err := receive(c, func(m notice) (bool, error) {
		if m.Error != nil {
			return false, fmt.Errorf("the wait ended with %s: %s", m.Error.Reason, m.Error.Message)
		}
		if m.Durable == nil {
			return false, nil
		}
		if *m.Durable != e.Row.N {
			return false, fmt.Errorf("durable %d, wanted %d", *m.Durable, e.Row.N)
		}
		e.Kind = "ack"
		e.Durable = *m.Durable
		e.Overwritten = m.Overwritten
		return true, nil
	})
	return e, err
}

// catchUp returns when this copy has every edit that was durable when it
// asked. The agent answers only after comparisons with enough other nodes, so
// the caller's deadline has to cover the time to reach them again.
func catchUp(ctx context.Context, c net.Conn) error {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if _, err := io.WriteString(c, "{\"id\":\"lab\",\"catchUp\":{}}\n"); err != nil {
		return err
	}
	err := receive(c, func(m notice) (bool, error) {
		if m.Error != nil {
			return false, fmt.Errorf("catching up ended with %s: %s", m.Error.Reason, m.Error.Message)
		}
		return m.CaughtUp, nil
	})
	if ctx.Err() != nil {
		return fmt.Errorf("no answer to catchUp: %w", ctx.Err())
	}
	return err
}

// catchUpNow asks the agent of this node. The agent can be away or restart
// meanwhile, and nothing tells a client when the socket answers again.
func catchUpNow(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	for {
		c, err := new(net.Dialer).DialContext(ctx, "unix", socket)
		if err == nil {
			err = catchUp(ctx, c)
			c.Close()
			if err == nil {
				return nil
			}
		}
		log.Printf("catching up: %v", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}

func (f *follower) follow(db *sql.DB) {
	for {
		c, err := net.DialTimeout("unix", socket, 2*time.Second)
		if err == nil {
			// Bound the life of each subscription. Reconnect reads the current counter.
			err = c.SetDeadline(time.Now().Add(2 * time.Hour))
			if err == nil {
				err = receive(c, func(m notice) (bool, error) {
					if m.Changed == nil || m.Site == "" {
						return false, errors.New("missing changed or site")
					}
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					return false, f.advance(ctx, db, m.Site, *m.Changed)
				})
			}
			c.Close()
		}
		log.Printf("following changes: %v", err)
		// Back off a failed subscription while the agent restarts.
		<-time.After(time.Second)
	}
}
