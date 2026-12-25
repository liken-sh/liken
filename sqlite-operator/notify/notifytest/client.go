package notifytest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
)

// client is one connection. The lock of the Server guards its fields.
type client struct {
	server *Server
	conn   pipeEnd
	wake   chan struct{}

	news  *notify.State // the latest one that is not written
	lines [][]byte
	open  int  // the requests with no written answer
	gone  bool // the program left
	last  bool // the connection ends after the lines
}

// accept needs the lock.
func (s *Server) accept(conn pipeEnd) {
	c := &client{server: s, conn: conn, wake: make(chan struct{}, 1)}
	if len(s.clients) >= maxClients {
		c.refuse("", "TooManyClients", fmt.Sprintf("The copy has %d connections already", maxClients))
		s.running.Go(c.write)
		return
	}
	s.clients[c] = true
	c.tell(s.current())
	s.running.Go(c.write)
	s.running.Go(c.read)
}

// tell, answer, and refuse need the lock.
func (c *client) tell(now notify.State) {
	c.news = &now
	c.nudge()
}

func (c *client) answer(line []byte) {
	c.lines = append(c.lines, line)
	c.nudge()
}

// refuse is the last line of a connection that broke a rule.
func (c *client) refuse(id, reason, message string) {
	c.last = true
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	c.answer(failure(id, reason, message, 0))
}

func (c *client) nudge() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *client) read() {
	defer c.leave()
	in := bufio.NewReaderSize(c.conn, maxLine)
	for {
		line, err := in.ReadSlice('\n')
		tooLong := errors.Is(err, bufio.ErrBufferFull)
		if errors.Is(err, io.EOF) && len(line) == 0 {
			// The program can close its side and still read the answers.
			c.conn.hangUp()
			return
		}
		// The last request can end without a newline.
		if err != nil && !tooLong && !errors.Is(err, io.EOF) {
			return
		}
		if !c.handle(line, tooLong) {
			return
		}
	}
}

// handle returns false when the connection ends.
func (c *client) handle(line []byte, tooLong bool) bool {
	s := c.server
	s.mu.Lock()
	defer s.mu.Unlock()
	if tooLong {
		c.refuse("", "InvalidRequest", fmt.Sprintf("A request has at most %d bytes", maxLine))
		return false
	}
	var q question
	if err := json.Unmarshal(line, &q); err != nil {
		c.refuse("", "InvalidRequest", "The request is not valid JSON: "+err.Error())
		return false
	}
	if len(q.ID) > maxID {
		c.refuse("", "InvalidRequest", fmt.Sprintf("An id has at most %d bytes", maxID))
		return false
	}
	if c.open++; c.open > maxRequests {
		c.refuse(q.ID, "TooManyRequests", fmt.Sprintf("A connection has at most %d open requests", maxRequests))
		return false
	}
	switch {
	case q.Wait != nil:
		site, err := strconv.ParseInt(q.Wait.Site, 10, 64)
		if err != nil {
			c.answer(failure(q.ID, "InvalidRequest", "wait.site is the site of liken_state as a string", q.Wait.Through))
			return true
		}
		s.ask(&request{client: c, id: q.ID, edits: notify.Edits{Site: site, From: q.Wait.From, Through: q.Wait.Through}})
	case q.Ready != nil:
		c.answer(ready(q.ID, s.reason, s.message))
	case q.CatchUp != nil:
		s.ask(&request{client: c, id: q.ID, catchUp: true})
	case q.Seal != nil:
		c.answer(encode(struct {
			ID     string `json:"id,omitempty"`
			Sealed bool   `json:"sealed"`
		}{q.ID, true}))
	default:
		c.refuse(q.ID, "InvalidRequest", "Send one of wait, ready, catchUp, and seal")
		return false
	}
	return true
}

// leave takes back the requests of a program that is gone.
func (c *client) leave() {
	s := c.server
	s.mu.Lock()
	defer s.mu.Unlock()
	c.gone = true
	if !c.last {
		c.conn.Close()
	}
	c.nudge()
	delete(s.clients, c)
	s.open = slices.DeleteFunc(s.open, func(r *request) bool { return r.client == c })
}

// write is the only writer of the connection. It waits for a program that
// does not read, and nothing else does.
func (c *client) write() {
	defer c.conn.Close()
	for range c.wake {
		for {
			c.server.mu.Lock()
			news, lines, ends := c.news, c.lines, c.last || c.gone
			c.news, c.lines = nil, nil
			c.server.mu.Unlock()
			if news == nil && len(lines) == 0 {
				if ends {
					return
				}
				break
			}
			if news != nil {
				if _, err := c.conn.Write(changed(*news)); err != nil {
					return
				}
			}
			for _, line := range lines {
				if _, err := c.conn.Write(line); err != nil {
					return
				}
				c.server.mu.Lock()
				c.open--
				c.server.mu.Unlock()
			}
		}
	}
}
