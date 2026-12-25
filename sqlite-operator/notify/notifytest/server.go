// Package notifytest is a fake agent of sqlite-operator, for the tests of a
// program that uses the package notify.
//
// The fake listens on no socket. Its connections are pipes in memory, so a
// test can run in a testing/synctest bubble, whose clock stops at a real
// socket. A new Server answers each request at once. The real agent does not
// promise that, so test a program also with Hold, ChangeSite, Overwrite, Doubt,
// and Stop.
//
//	server := notifytest.New()
//	server.Hold()
//	go program(server.Client())
//	synctest.Wait()
//	// server.Open() is 1, and the program has confirmed nothing.
//	server.Release()
//
// The tests of sqlite-operator run one table of cases with this fake and with
// the real agent.
package notifytest

import (
	"context"
	"net"
	"os"
	"slices"
	"sync"
	"syscall"

	"github.com/liken-sh/liken/sqlite-operator/notify"
)

// firstSite needs more bits than a JSON number has.
const firstSite = 5077331094372291473

// Server is the agent of one copy, with as many other nodes as a wait needs.
// Any number of goroutines can use it.
type Server struct {
	file func() notify.State

	mu      sync.Mutex
	state   notify.State // the last one that the programs were told
	stopped bool
	held    bool
	reason  string // why the copy is not ready
	message string
	lost    []lostEdit
	doubts  []notify.Row
	settled int64 // the counter at which doubtful rows were replaced last
	clients map[*client]bool
	open    []*request // the oldest first
	running sync.WaitGroup
}

// lostEdit is an edit of this copy that lost to one of another node.
type lostEdit struct {
	site, n int64
	row     notify.Row
}

// request is a wait or a request to catch up that has no answer yet.
type request struct {
	client  *client
	id      string // the one that the program gave
	catchUp bool
	edits   notify.Edits
}

// New returns the agent of an empty copy that is only in memory. The test
// makes edits with Commit.
func New() *Server {
	return &Server{state: notify.State{Site: firstSite}, clients: map[*client]bool{}}
}

// NewFor returns the agent of a copy that the test has, for example a SQLite
// file with a table liken_state. state gives the present State. It is called
// from other goroutines, and must not call the Server.
//
// The Server does not see when that State changes, so the test calls Changed.
func NewFor(state func() notify.State) *Server {
	s := New()
	s.file, s.state = state, state()
	return s
}

// Client returns a client of the fake.
func (s *Server) Client() *notify.Client { return notify.NewWithDial(s.Dial) }

// Dial opens a connection. It has the method CloseWrite, as the one of a Unix
// socket does. While the Server is stopped, it fails as a dial to
// a socket fails when nobody listens.
func (s *Server) Dial(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}
	near, far := newPipe()
	s.accept(far)
	return near, nil
}

// Commit makes edits of that many rows in one transaction of a program on
// this node, and returns what a wait for them needs. A Server of NewFor has
// no use for it, because there the test writes to its file.
func (s *Server) Commit(rows int) notify.Edits {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inMemory("Commit")
	e := notify.Edits{Site: s.state.Site, From: s.state.Seq, Through: s.state.Seq + int64(rows)}
	s.announce(notify.State{Site: s.state.Site, Seq: e.Through})
	return e
}

// Changed tells the programs the State of the file. When its Site is another
// one, every open wait ends with SiteChanged.
func (s *Server) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.announce(s.current())
}

// ChangeSite gives the copy another site, as a repair of its file does. Every
// open wait ends with SiteChanged. In the test of a Server of NewFor, change
// the site in the file and call Changed.
func (s *Server) ChangeSite() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inMemory("ChangeSite")
	s.announce(notify.State{Site: s.state.Site + 1, Seq: s.state.Seq})
}

// Overwrite lets the edit with the counter n lose to an edit of another node.
// Every wait for a range with n in it names the row, if it has no answer yet.
// A Row without a table is one that the agent cannot name, so the answer only
// counts it.
//
// A Server of New also counts the change that this makes in the copy. With
// one of NewFor, write the other contents of the row to the file.
func (s *Server) Overwrite(n int64, row notify.Row) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.current()
	s.lost = append(s.lost, lostEdit{now.Site, n, row})
	if s.file == nil {
		s.announce(notify.State{Site: now.Site, Seq: now.Seq + 1})
	}
}

// State is what a program reads from liken_state. A Server of NewFor has it from its
// function.
func (s *Server) State() notify.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current()
}

// Doubt damages these rows and repairs the copy. The rows have the contents that the
// agent found, and any edit of another node can replace those. So the copy gets
// another site, and each open wait ends with SiteChanged. Until Settle, a wait for
// everything names the rows. A Row without a table is one that the agent cannot name.
//
// With a Server of NewFor, change the site in the file first.
func (s *Server) Doubt(rows ...notify.Row) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.current()
	s.doubts, s.settled = append(s.doubts, rows...), 0
	if s.file == nil {
		now.Site++
	}
	s.announce(now)
}

// Settle replaces each row of Doubt with the contents of another node. A wait for
// everything that the program read before that says so.
//
// A Server of New also counts the changes in the copy. With one of NewFor, write the
// other contents to the file first.
func (s *Server) Settle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.current()
	if s.file == nil {
		now.Seq += int64(len(s.doubts))
	}
	s.doubts, s.settled = nil, now.Seq
	s.announce(now)
}

// Hold takes the other nodes out of reach. Waits and requests to catch up
// stay open until Release.
func (s *Server) Hold() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = true
}

// Release ends Hold and answers the open requests.
func (s *Server) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = false
	s.settle()
}

// NotReady makes the copy not ready, for a reason such as Filling. With the
// reason WaitingForSchema, a request to catch up stays open until Ready.
func (s *Server) NotReady(reason, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reason, s.message = reason, message
	s.settle()
}

// Ready ends NotReady. A new Server is ready.
func (s *Server) Ready() { s.NotReady("", "") }

// Stop ends every connection, as the end of the agent does, and returns when
// the goroutines of the Server have ended. The copy keeps its State.
func (s *Server) Stop() {
	s.mu.Lock()
	s.stopped = true
	for c := range s.clients {
		c.conn.Close()
	}
	s.mu.Unlock()
	s.running.Wait()
}

// Start accepts connections again after Stop.
func (s *Server) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = false
}

// Open is the number of waits and requests to catch up that have no answer
// yet, and whose program is still there.
func (s *Server) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.open)
}

// The methods below need the lock.

func (s *Server) inMemory(method string) {
	if s.file != nil {
		panic("notifytest: a Server of NewFor has no " + method + ": change the file and call Changed")
	}
}

func (s *Server) current() notify.State {
	if s.file != nil {
		return s.file()
	}
	return s.state
}

// announce tells every program the State. A slow one gets only the last.
func (s *Server) announce(now notify.State) {
	if now.Site != s.state.Site {
		s.open = slices.DeleteFunc(s.open, func(r *request) bool {
			if !r.catchUp {
				r.client.answer(siteChanged(r.id, r.edits, now))
			}
			return !r.catchUp
		})
	}
	s.state = now
	for c := range s.clients {
		c.tell(now)
	}
}

// ask answers the request, or keeps it.
func (s *Server) ask(r *request) {
	if now := s.current(); !r.catchUp {
		if refusal := refuse(r.id, r.edits, now); refusal != nil {
			r.client.answer(refusal)
			return
		}
	}
	s.open = append(s.open, r)
	s.settle()
}

func (s *Server) settle() {
	if s.held {
		return
	}
	s.open = slices.DeleteFunc(s.open, func(r *request) bool {
		switch {
		case !r.catchUp:
			rows, unnamed, replaced := s.overwritten(r.edits)
			r.client.answer(durable(r.id, r.edits.Through, rows, unnamed, replaced))
		case s.reason == waitingForSchema:
			return false
		default:
			r.client.answer(caughtUp(r.id))
		}
		return true
	})
}

// overwritten names each row of the edits that lost, once, and counts those
// without a name. A wait with no edits is one for everything, and has the doubtful
// rows.
func (s *Server) overwritten(e notify.Edits) (rows []notify.Row, unnamed int, replaced bool) {
	rows = []notify.Row{}
	add := func(row notify.Row) {
		same := func(r notify.Row) bool { return r.Table == row.Table && slices.Equal(r.Key, row.Key) }
		switch {
		case row.Table == "":
			unnamed++
		case !slices.ContainsFunc(rows, same):
			rows = append(rows, row)
		}
	}
	if e.From == e.Through {
		for _, row := range s.doubts {
			add(row)
		}
		return rows, unnamed, e.Through < s.settled
	}
	for _, l := range s.lost {
		if l.site == e.Site && l.n > e.From && l.n <= e.Through {
			add(l.row)
		}
	}
	return rows, unnamed, false
}
