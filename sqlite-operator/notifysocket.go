package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

const (
	notifySocket = "notify.sock"
	// maxLine is the longest request, and about the longest answer. An
	// answer names no more rows than fit, and counts the others.
	maxLine = 16 << 10
	// maxClients and maxRequests bound what the programs of a node can hold.
	maxClients  = 256
	maxRequests = 64
	// maxID is the longest id of a request, in bytes.
	maxID = 64
)

// hub is notify.sock of one copy. The agent restarts and the file stays, so
// a program connects again after its connection ends.
type hub struct {
	d        *database
	listener *net.UnixListener

	mu        sync.Mutex
	clients   map[*client]bool
	due       map[*client]bool // those that have something for the copy
	seq, site int64
	ids       uint64
	closed    bool
}

func newHub(d *database) *hub {
	return &hub{d: d, clients: map[*client]bool{}, due: map[*client]bool{}}
}

// listen makes the socket once. The directory exists when the store is open.
func (h *hub) listen() error {
	if h.listener != nil {
		return nil
	}
	path := filepath.Join(h.d.dir(), notifySocket)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	// Any user of a pod can use the database, so any can ask about it.
	if err := openToAll(path); err != nil {
		return errors.Join(err, listener.Close())
	}
	// The next listener removes the name. After a crash of the agent, a listener
	// that ends late would remove the socket of the next agent.
	listener.SetUnlinkOnClose(false)
	h.listener = listener
	go h.accept(listener)
	return nil
}

func (h *hub) accept(listener *net.UnixListener) {
	for {
		conn, err := listener.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// The process has no more files. A client that leaves gives one
			// back, and nothing announces that.
			h.d.log.Error("Accepting a program", "error", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		c := &client{hub: h, conn: conn, wake: make(chan struct{}, 1), waits: map[uint64]bool{}}
		h.mu.Lock()
		full, closed := len(h.clients) >= maxClients, h.closed
		if !full && !closed {
			h.clients[c] = true
			c.seq, c.site, c.news = h.seq, h.site, h.site != 0
		}
		h.mu.Unlock()
		if full || closed {
			if full {
				conn.SetWriteDeadline(time.Now().Add(time.Second))
				conn.Write(failure("", "TooManyClients", fmt.Sprintf("The copy has %d connections already", maxClients), 0))
			}
			conn.Close()
			continue
		}
		go c.write()
		go c.read()
		nudge(c.wake)
	}
}

func (h *hub) close() {
	h.mu.Lock()
	h.closed = true
	clients := h.clients
	h.clients = map[*client]bool{}
	h.mu.Unlock()
	if h.listener != nil {
		h.listener.Close()
	}
	for c := range clients {
		c.conn.Close()
	}
}

// change tells every program the latest counter. One that is slow sees only
// the last one.
func (h *hub) change(seq, site int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq, h.site = seq, site
	for c := range h.clients {
		c.mu.Lock()
		c.seq, c.site, c.news = seq, site, true
		c.mu.Unlock()
		nudge(c.wake)
	}
}

// The requests of a program stay with its client, which has a limit, until the
// copy takes them. The copy can be busy or closed for long. When each request
// or each end of a connection was a function in the mailbox, a program that
// connects again and again could fill the memory of the agent.

// put says that the copy has to look at a client.
func (h *hub) put(c *client) {
	h.mu.Lock()
	h.due[c] = true
	h.mu.Unlock()
	nudge(h.d.box.wake)
}

func (h *hub) next() *client {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.due {
		delete(h.due, c)
		return c
	}
	return nil
}

// serveEach is how many requests the copy takes in one turn.
const serveEach = 4 * maxRequests

// serve takes the requests of the programs. It runs on the goroutine of the
// copy. After an error the others wait until the copy is open again.
func (h *hub) serve(l *live) error {
	for range serveEach {
		c := h.next()
		if c == nil {
			return nil
		}
		ask, more, gone := c.take()
		if gone {
			l.forget(c)
			continue
		}
		if more {
			h.put(c)
		}
		if ask != nil {
			if err := ask(l); err != nil {
				return err
			}
		}
	}
	nudge(h.d.box.wake) // Some can be left.
	return nil
}

func (h *hub) id() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ids++
	return h.ids
}

// client is one program. What is queued for it is one line for each open
// request, so a program that never reads holds a bounded amount.
type client struct {
	hub  *hub
	conn *net.UnixConn
	wake chan struct{}

	mu        sync.Mutex
	seq, site int64
	news      bool
	lines     [][]byte
	open      int                 // the requests with no written answer
	asks      []func(*live) error // what the copy did not take yet
	known     bool                // the copy took something, and has to forget it
	waits     map[uint64]bool
	gone      bool
	last      bool // the connection ends after the lines
}

// question is a request. Every line that answers it has its ID, so that a
// program can tell the answers of two open requests apart.
type question struct {
	ID   string `json:"id"`
	Wait *struct {
		Site    string `json:"site"`
		From    int64  `json:"from"`
		Through int64  `json:"through"`
	} `json:"wait"`
	Ready *struct {
		// CaughtUp is for a keeper. A program can start with a copy that compared once,
		// and a keeper stands for a node that has everything.
		CaughtUp bool `json:"caughtUp"`
	} `json:"ready"`
	CatchUp *struct{} `json:"catchUp"`
	// Seal is for a backup, which copies the file with every checksum in it.
	Seal *struct{} `json:"seal"`
}

func (c *client) read() {
	defer c.leave()
	in := bufio.NewReaderSize(c.conn, maxLine)
	for {
		line, err := in.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			c.refuse("", "InvalidRequest", fmt.Sprintf("A request has at most %d bytes", maxLine))
			return
		}
		if errors.Is(err, io.EOF) && len(line) == 0 {
			// Some programs close their side after the last request, and still
			// read the answers.
			hangUp(c.conn)
			return
		}
		// The last request can end without a newline.
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		var q question
		if err := json.Unmarshal(line, &q); err != nil {
			c.refuse("", "InvalidRequest", "The request is not valid JSON: "+err.Error())
			return
		}
		if len(q.ID) > maxID {
			c.refuse("", "InvalidRequest", fmt.Sprintf("An id has at most %d bytes", maxID))
			return
		}
		c.mu.Lock()
		c.open++
		many := c.open > maxRequests
		c.mu.Unlock()
		if many {
			c.refuse(q.ID, "TooManyRequests", fmt.Sprintf("A connection has at most %d open requests", maxRequests))
			return
		}
		if !c.handle(q) {
			c.refuse(q.ID, "InvalidRequest", "Send one of wait, ready, catchUp, and seal")
			return
		}
	}
}

// hangUp returns when the program closed both sides of the connection. A read
// cannot tell, because it returns the same at the end of one side.
func hangUp(conn *net.UnixConn) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	// The kernel wakes the wait when the other side closes, so this function
	// does not run on a timer. An error means that this side is closed.
	raw.Read(func(fd uintptr) bool {
		for {
			// With no event to ask for, poll still reports POLLHUP and POLLERR.
			n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd)}}, 0)
			if !errors.Is(err, unix.EINTR) {
				return n > 0 || err != nil
			}
		}
	})
}

func (c *client) handle(q question) bool {
	d := c.hub.d
	switch {
	case q.Wait != nil:
		site, err := strconv.ParseInt(q.Wait.Site, 10, 64)
		if err != nil {
			c.answer(failure(q.ID, "InvalidRequest", "wait.site is the site of liken_state as a string", q.Wait.Through))
			return true
		}
		w := &waiting{client: c, id: q.ID, site: site, from: q.Wait.From, through: q.Wait.Through, began: time.Now()}
		id := c.hub.id()
		c.mu.Lock()
		c.waits[id] = true
		c.mu.Unlock()
		c.ask(func(l *live) error { return l.wait(id, w) })
	case q.Ready != nil:
		s := d.board.read()
		reply := struct {
			ID      string `json:"id,omitempty"`
			Ready   bool   `json:"ready"`
			Reason  string `json:"reason,omitempty"`
			Message string `json:"message,omitempty"`
		}{ID: q.ID, Ready: s.ready}
		switch {
		case q.Ready.CaughtUp && s.behind != "" && (s.ready || s.reason == "Filling"):
			reply.Ready, reply.Reason, reply.Message = false, "NotCaughtUp", s.behind
		case !s.ready:
			reply.Reason, reply.Message = s.reason, s.message
		}
		c.answer(encode(reply))
	case q.CatchUp != nil:
		c.ask(func(l *live) error {
			if c.left() {
				return nil
			}
			l.catching.ask(c, func() {
				c.answer(encode(struct {
					ID       string `json:"id,omitempty"`
					CaughtUp bool   `json:"caughtUp"`
				}{q.ID, true}))
			})
			return nil
		})
	case q.Seal != nil:
		c.ask(func(l *live) error {
			if c.left() {
				return nil
			}
			out, sealed, err := l.copy.Seal(l.clock.now())
			if err := l.event(out, err); err != nil {
				return err
			}
			c.answer(encode(struct {
				ID     string `json:"id,omitempty"`
				Sealed bool   `json:"sealed"`
			}{q.ID, sealed}))
			return nil
		})
	default:
		return false
	}
	return true
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // Only strings, numbers, and booleans get here.
	}
	return append(b, '\n')
}

// failure is the answer to a request that cannot be done. through is the one
// of a wait.
func failure(id, reason, message string, through int64) []byte {
	var f struct {
		ID    string `json:"id,omitempty"`
		Error struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
			Through int64  `json:"through,omitempty"`
		} `json:"error"`
	}
	f.ID, f.Error.Reason, f.Error.Message, f.Error.Through = id, reason, message, through
	return encode(f)
}

func (c *client) answer(line []byte) {
	c.mu.Lock()
	c.lines = append(c.lines, line)
	c.mu.Unlock()
	nudge(c.wake)
}

// refuse is the last line of a connection that broke a rule.
func (c *client) refuse(id, reason, message string) {
	c.mu.Lock()
	c.lines = append(c.lines, failure(id, reason, message, 0))
	c.last = true
	c.mu.Unlock()
	nudge(c.wake)
	// The writer closes the connection. Until then, read nothing more.
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
}

func (c *client) ask(f func(*live) error) {
	c.mu.Lock()
	c.asks = append(c.asks, f)
	c.mu.Unlock()
	c.hub.put(c)
}

// take gives the next request to the copy.
func (c *client) take() (ask func(*live) error, more, gone bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.known = true
	if len(c.asks) > 0 {
		ask, c.asks = c.asks[0], c.asks[1:]
	}
	return ask, len(c.asks) > 0, c.gone
}

func (c *client) left() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gone
}

// leave ends the requests of a program that is gone.
func (c *client) leave() {
	c.mu.Lock()
	last := c.last
	c.gone, c.asks = true, nil
	known := c.known
	c.mu.Unlock()
	if !last {
		c.conn.Close()
	}
	nudge(c.wake)
	c.hub.mu.Lock()
	delete(c.hub.clients, c)
	delete(c.hub.due, c)
	c.hub.mu.Unlock()
	if known {
		c.hub.put(c)
	}
}

// forget ends what the copy has of a program that is gone.
func (l *live) forget(c *client) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.waits {
		delete(l.d.waits, id)
		l.copy.Cancel(id)
	}
	clear(c.waits)
	l.catching.leave(c)
}

// write is the only writer of the connection. It waits for a program that
// does not read, and nothing waits for it.
func (c *client) write() {
	defer c.conn.Close()
	for range c.wake {
		for {
			c.mu.Lock()
			lines, last, gone, news := c.lines, c.last, c.gone, c.news
			seq, site := c.seq, c.site
			c.lines, c.news = nil, false
			c.mu.Unlock()
			if len(lines) == 0 && !news {
				if last || gone {
					return
				}
				break
			}
			if news {
				if _, err := c.conn.Write(encode(struct {
					Changed int64  `json:"changed"`
					Site    string `json:"site"`
				}{seq, strconv.FormatInt(site, 10)})); err != nil {
					return
				}
			}
			for _, line := range lines {
				if _, err := c.conn.Write(line); err != nil {
					return
				}
				c.mu.Lock()
				c.open--
				c.mu.Unlock()
			}
		}
	}
}

// waiting is a program that asked when its edits are safe.
type waiting struct {
	client              *client
	id                  string // the one that the program gave
	site, from, through int64
	began               time.Time
}

func (l *live) wait(id uint64, w *waiting) error {
	if w.client.left() {
		return nil
	}
	l.d.waits[id] = w
	return l.event(l.copy.Wait(l.clock.now(), id, w.site, w.from, w.through))
}

func (l *live) answer(a replica.Answer) {
	w := l.d.waits[a.ID]
	if w == nil {
		return
	}
	delete(l.d.waits, a.ID)
	w.client.mu.Lock()
	delete(w.client.waits, a.ID)
	w.client.mu.Unlock()
	if a.Err != nil {
		reason := "InvalidRequest"
		if errors.Is(a.Err, replica.ErrSiteChanged) {
			reason = "SiteChanged"
		}
		w.client.answer(failure(w.id, reason, a.Err.Error(), w.through))
		return
	}
	// The program asks after its commit, so the time starts at the commit.
	began := w.began
	for _, n := range l.notes {
		if n.seq >= w.through {
			if n.at.Before(began) {
				began = n.at
			}
			break
		}
	}
	if w.from < w.through {
		l.d.agent.metrics.durable(l.d, time.Since(began))
	}
	w.client.answer(durableLine(w.id, a))
}

type overwritten struct {
	Table string   `json:"table"`
	Key   []string `json:"key"`
}

// durableLine names the overwritten edits, or the doubtful rows, that fit, and counts
// the others.
func durableLine(id string, a replica.Answer) []byte {
	reply := struct {
		ID          string        `json:"id,omitempty"`
		Durable     int64         `json:"durable"`
		Overwritten []overwritten `json:"overwritten"`
		Unnamed     int           `json:"unnamed,omitempty"`
		Replaced    bool          `json:"replaced,omitempty"`
	}{ID: id, Durable: a.Durable, Overwritten: []overwritten{}, Unnamed: a.Unnamed, Replaced: a.Replaced}
	size := len(encode(id))
	for i, key := range a.Overwritten {
		o := overwritten{Table: key.Table, Key: keyStrings(key)}
		if size += len(encode(o)); size > maxLine-256 {
			reply.Unnamed += len(a.Overwritten) - i
			break
		}
		reply.Overwritten = append(reply.Overwritten, o)
	}
	return encode(reply)
}

// keyStrings has each value of a key as a string, because a JSON number
// cannot hold every integer. A blob is in hexadecimal.
func keyStrings(k replica.Key) []string {
	out := []string{}
	for _, v := range k.Values {
		switch v.Type {
		case replica.Integer:
			out = append(out, strconv.FormatInt(v.Integer, 10))
		case replica.Real:
			out = append(out, strconv.FormatFloat(v.Real, 'g', -1, 64))
		case replica.Blob:
			out = append(out, hex.EncodeToString(v.Bytes))
		default:
			out = append(out, string(v.Bytes))
		}
	}
	return out
}

func keyText(k replica.Key) string { return fmt.Sprintf("%.200q", keyStrings(k)) }

// openToAll lets every user connect. Root in a container can put a link in the
// place of the socket, so this changes the file that it looked at.
func openToAll(path string) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return fmt.Errorf("%s is not the socket of the agent any more", path)
	}
	return os.Chmod(fmt.Sprintf("/proc/self/fd/%d", fd), 0o666)
}
