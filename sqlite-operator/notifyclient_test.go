package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// The cases below run with the fake agent of notify/notifytest and with a
// real one, so that a test that passes with the fake says something about the
// real agent. They are here because the real one is in this package. The
// tests of notify/ have what depends on the client alone.

// notifyAgent is one of the two agents. Its copy has the table plays.
type notifyAgent interface {
	dial(context.Context) (net.Conn, error)
	client() *notify.Client
	// commit writes a new row.
	commit(id string) notify.Edits
	state(context.Context) (notify.State, error)
	// hold takes the other nodes out of reach until release.
	hold()
	release()
	// overwrite lets the edit of the row lose to another node. The agent
	// learns it at release.
	overwrite(id string, e notify.Edits)
	changeSite()
	// needSchema gives the other nodes a row with a column that this copy does
	// not have, until takeSchema.
	needSchema()
	takeSchema()
	stop()
	start()
	// open is how many requests have no answer.
	open() int
}

// fakeAgent runs in a synctest bubble.
type fakeAgent struct{ *notifytest.Server }

func (f fakeAgent) dial(ctx context.Context) (net.Conn, error) { return f.Dial(ctx) }
func (f fakeAgent) client() *notify.Client                     { return f.Client() }
func (f fakeAgent) commit(string) notify.Edits                 { return f.Commit(1) }
func (f fakeAgent) hold()                                      { f.Hold() }
func (f fakeAgent) release()                                   { f.Release() }
func (f fakeAgent) changeSite()                                { f.ChangeSite() }
func (f fakeAgent) takeSchema()                                { f.Ready() }
func (f fakeAgent) stop()                                      { f.Stop() }
func (f fakeAgent) start()                                     { f.Start() }
func (f fakeAgent) open() int                                  { return f.Open() }

// state is what the agent says at the start of a connection.
func (f fakeAgent) state(ctx context.Context) (s notify.State, err error) {
	enough := errors.New("enough")
	err = f.Client().Follow(ctx, func(now notify.State) error { s = now; return enough })
	if errors.Is(err, enough) {
		err = nil
	}
	return s, err
}

func (f fakeAgent) needSchema() {
	f.NotReady("WaitingForSchema", "Rows of other nodes wait for a schema that has their table and their columns")
}

func (f fakeAgent) overwrite(id string, e notify.Edits) {
	f.Overwrite(e.Through, notify.Row{Table: "plays", Key: []string{id}})
}

// realAgent is the one of the node a, whose copy is not durable. The Database
// needs two copies, so a wait needs both keepers.
type realAgent struct {
	w     *world
	a     *machine
	boots int
}

func (r *realAgent) path() string { return filepath.Join(r.a.copyDir(), notifySocket) }

func (r *realAgent) dial(ctx context.Context) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "unix", r.path())
}

func (r *realAgent) client() *notify.Client { return notify.New(r.path()) }

func (r *realAgent) commit(id string) notify.Edits { return notify.Edits(r.a.set(id, 1)) }

// state reads the file in the process of the program, as sql.DB would. See
// program for why this process must not open it.
func (r *realAgent) state(context.Context) (s notify.State, err error) {
	result, err := r.a.run(programCommand{SQL: "SELECT site || ' ' || seq FROM liken_state"})
	if err == nil {
		_, err = fmt.Sscan(result.Row, &s.Site, &s.Seq)
	}
	return s, err
}

func (r *realAgent) split(cut bool) {
	r.w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, cut)
}

func (r *realAgent) hold()    { r.split(true) }
func (r *realAgent) release() { r.split(false) }

func (r *realAgent) overwrite(id string, _ notify.Edits) {
	time.Sleep(3 * time.Millisecond) // so that this edit is the later one
	b := r.w.nodes["b-keeper"]
	b.notify().durable(b.set(id, 2))
}

// changeSite restarts the node, as far as the agent can tell.
func (r *realAgent) changeSite() {
	r.stop()
	r.boots++
	r.a.boot = fmt.Sprintf("another-boot-%d", r.boots)
	r.start()
}

// needSchema gives a an API server of its own, which has the old schema.
func (r *realAgent) needSchema() {
	w, b := r.w, r.w.nodes["b-keeper"]
	late := newControlPlane(w.root)
	late.put("databases", aDatabase(firstSchema))
	late.put("endpointslices", w.slice())
	for name := range w.nodes {
		late.put("nodes", aNode(name, strings.HasSuffix(name, "-keeper")))
	}
	r.stop()
	r.a.api = late
	r.a.start().use()
	w.api.put("databases", aDatabase(nextSchema))
	eventually(w.t, "b has the new column", func() bool {
		return b.exec("INSERT INTO plays(id, note) VALUES ('needs a schema', 'good')") == nil
	})
	b.notify().durable(b.set("needs a schema", 1)) // Both keepers have it.
	eventually(w.t, "a waits for the schema", func() bool {
		refused, ok := errors.AsType[*notify.Error](r.client().Ready(w.t.Context()))
		return ok && refused.Reason == "WaitingForSchema"
	})
}

func (r *realAgent) takeSchema() { r.a.api.put("databases", aDatabase(nextSchema)) }

func (r *realAgent) stop()  { r.a.stop() }
func (r *realAgent) start() { r.a.start() }

func (r *realAgent) open() (n int) {
	agent := r.a.agent.Load()
	agent.mu.Lock()
	d := agent.databases[mustUID(databaseUID)]
	agent.mu.Unlock()
	if d == nil {
		return 0
	}
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for c := range d.hub.clients {
		c.mu.Lock()
		n += c.open
		c.mu.Unlock()
	}
	return n
}

// socketCase has the test and an agent with no open request, whose other
// nodes are in reach. It leaves the agent like that.
type socketCase struct {
	name string
	run  func(t *testing.T, a notifyAgent)
}

var socketCases = []socketCase{
	{"a write becomes safe", aSafeWrite},
	{"a catch-up", aCatchUpOfAClient},
	{"the agent restarts during a wait", aRestartDuringAWait},
	{"the agent restarts during a catch-up", aRestartDuringACatchUp},
	{"two clients", twoClients},
	{"a line arrives in parts", aLineInParts},
	{"the context ends during a wait", aCancelledWait},
	{"the site changes during a wait", aNewSiteDuringAWait},
	{"the site changes while a program waits for everything", aNewSiteDuringAWaitForAll},
	{"another node overwrites an edit", anOverwrittenEdit},
	{"another node overwrites more edits than an answer names", manyOverwrittenEdits},
	{"the agent refuses a request", aRefusedRequest},
	{"a program follows the changes", aFollower},
	{"many requests on one connection", manyRequests},
	{"a program closes its side of the connection", aClosedSide},
	{"the errors and the limits of the protocol", theProtocol},
	{"a catch-up waits for a schema", aCatchUpWithoutTheSchema},
}

func TestTheClientWithTheFakeAgent(t *testing.T) {
	for _, c := range socketCases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := notifytest.New()
				defer server.Stop()
				c.run(t, fakeAgent{server})
			})
		})
	}
}

func TestTheClientWithTheRealAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.pace.Drain = 50 * time.Millisecond // Some cases stop an agent that reaches nobody.
	for _, m := range w.nodes {
		m.start()
	}
	for _, m := range w.nodes {
		m.use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	agent := &realAgent{w: w, a: w.nodes["a"]}
	var scenarios []scenario
	for _, c := range socketCases {
		scenarios = append(scenarios, scenario{c.name, func(t *testing.T, _ *world) { c.run(t, agent) }})
	}
	w.play(scenarios)
}

// call starts a call, whose context ends with the test.
func call(t *testing.T, f func(context.Context) error) <-chan error {
	ended := make(chan error, 1)
	go func() { ended <- f(t.Context()) }()
	return ended
}

func result(t *testing.T, ended <-chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(within):
		t.Fatalf("the call did not end within %s", within)
		return nil
	}
}

// waitFor starts a wait for the edits.
func waitFor(t *testing.T, a notifyAgent, e notify.Edits) <-chan error {
	return call(t, func(ctx context.Context) error { return a.client().Wait(ctx, e) })
}

func hasOpen(t *testing.T, a notifyAgent, want int) {
	t.Helper()
	eventually(t, fmt.Sprintf("%d requests are open", want), func() bool { return a.open() == want })
}

func refusedFor(t *testing.T, err error, reason string) {
	t.Helper()
	if refused, ok := errors.AsType[*notify.Error](err); !ok || refused.Reason != reason || refused.Message == "" {
		t.Fatalf("the call ended with %v, want the reason %s and a message", err, reason)
	}
}

func aSafeWrite(t *testing.T, a notifyAgent) {
	check(t, result(t, waitFor(t, a, a.commit("safe"))))
	check(t, result(t, call(t, func(ctx context.Context) error { return a.client().WaitAll(ctx, a.state) })))
	check(t, result(t, call(t, a.client().Ready)))
}

func aCatchUpOfAClient(t *testing.T, a notifyAgent) {
	a.hold()
	ended := call(t, a.client().CatchUp)
	hasOpen(t, a, 1)
	a.release()
	check(t, result(t, ended))
}

func aRestartDuringAWait(t *testing.T, a notifyAgent) {
	a.hold()
	ended := waitFor(t, a, a.commit("restart"))
	hasOpen(t, a, 1)
	a.stop()
	a.start()
	hasOpen(t, a, 1)
	a.release()
	check(t, result(t, ended))
}

func aRestartDuringACatchUp(t *testing.T, a notifyAgent) {
	a.hold()
	ended := call(t, a.client().CatchUp)
	hasOpen(t, a, 1)
	a.stop()
	a.start()
	hasOpen(t, a, 1)
	a.release()
	check(t, result(t, ended))
}

// twoClients also has two waits that end at the same counter.
func twoClients(t *testing.T, a notifyAgent) {
	a.hold()
	first, second := a.commit("first of two"), a.commit("second of two")
	one := waitFor(t, a, first)
	two := waitFor(t, a, second)
	both := waitFor(t, a, notify.Edits{Site: first.Site, From: first.From, Through: second.Through})
	hasOpen(t, a, 3)
	a.overwrite("first of two", first)
	a.release()
	for _, ended := range []<-chan error{one, both} {
		if _, ok := errors.AsType[*notify.OverwrittenError](result(t, ended)); !ok {
			t.Error("a wait that has the overwritten edit does not say so")
		}
	}
	check(t, result(t, two))
}

// inParts is a connection that gives a few bytes at a time.
type inParts struct{ net.Conn }

func (p inParts) Read(b []byte) (int, error) { return p.Conn.Read(b[:min(len(b), 7)]) }

func aLineInParts(t *testing.T, a notifyAgent) {
	client := notify.NewWithDial(func(ctx context.Context) (net.Conn, error) {
		conn, err := a.dial(ctx)
		if err != nil {
			return nil, err
		}
		return inParts{conn}, nil
	})
	e := a.commit("in parts")
	check(t, result(t, call(t, func(ctx context.Context) error { return client.Wait(ctx, e) })))
}

func aCancelledWait(t *testing.T, a notifyAgent) {
	a.hold()
	e := a.commit("cancelled")
	ctx, cancel := context.WithCancel(t.Context())
	given := call(t, func(context.Context) error { return a.client().Wait(ctx, e) })
	other := waitFor(t, a, e)
	hasOpen(t, a, 2)
	cancel()
	if err := result(t, given); !errors.Is(err, context.Canceled) {
		t.Errorf("the call ended with %v, want %v", err, context.Canceled)
	}
	hasOpen(t, a, 1)
	a.release()
	check(t, result(t, other))
}

func aNewSiteDuringAWait(t *testing.T, a notifyAgent) {
	a.hold()
	ended := waitFor(t, a, a.commit("new site"))
	hasOpen(t, a, 1)
	a.changeSite()
	refusedFor(t, result(t, ended), notify.SiteChanged)
	a.release()
}

func aNewSiteDuringAWaitForAll(t *testing.T, a notifyAgent) {
	a.hold()
	a.commit("everything")
	var sites []int64
	ended := call(t, func(ctx context.Context) error {
		return a.client().WaitAll(ctx, func(ctx context.Context) (notify.State, error) {
			s, err := a.state(ctx)
			sites = append(sites, s.Site)
			return s, err
		})
	})
	hasOpen(t, a, 1)
	a.changeSite()
	a.release()
	check(t, result(t, ended))
	if len(sites) != 2 || sites[0] == sites[1] {
		t.Errorf("the program read the sites %v, want two that differ", sites)
	}
}

func anOverwrittenEdit(t *testing.T, a notifyAgent) {
	a.hold()
	e := a.commit("overwritten")
	ended := waitFor(t, a, e)
	hasOpen(t, a, 1)
	a.overwrite("overwritten", e)
	a.release()
	lost, ok := errors.AsType[*notify.OverwrittenError](result(t, ended))
	equal(t, ok, true)
	equal(t, *lost, notify.OverwrittenError{Rows: []notify.Row{{Table: "plays", Key: []string{"overwritten"}}}})
}

func manyOverwrittenEdits(t *testing.T, a notifyAgent) {
	const rows = 20
	a.hold()
	var all notify.Edits
	edits := map[string]notify.Edits{}
	for i := range rows {
		id := fmt.Sprintf("%02d%s", i, strings.Repeat("x", 1000))
		edits[id] = a.commit(id)
		if i == 0 {
			all = edits[id]
		}
		all.Through = edits[id].Through
	}
	ended := waitFor(t, a, all)
	hasOpen(t, a, 1)
	for id, e := range edits {
		a.overwrite(id, e)
	}
	a.release()
	lost, ok := errors.AsType[*notify.OverwrittenError](result(t, ended))
	equal(t, ok, true)
	equal(t, len(lost.Rows)+lost.Unnamed, rows)
	equal(t, lost.Unnamed, 5)
}

func aRefusedRequest(t *testing.T, a notifyAgent) {
	e := a.commit("refused")
	e.Through += 1000 // The copy has no such edits.
	refusedFor(t, result(t, waitFor(t, a, e)), "InvalidRequest")
}

func aFollower(t *testing.T, a notifyAgent) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	heard := make(chan notify.State, 1000)
	ended := call(t, func(context.Context) error {
		return a.client().Follow(ctx, func(s notify.State) error { heard <- s; return nil })
	})
	hears := func(e notify.Edits) {
		t.Helper()
		limit := time.After(within)
		for {
			select {
			case s := <-heard:
				if s.Site == e.Site && s.Seq >= e.Through {
					return
				}
			case <-limit:
				t.Fatalf("nobody told about the edits %+v", e)
			}
		}
	}
	hears(a.commit("followed"))
	a.stop()
	meanwhile := a.commit("without the agent")
	a.start()
	hears(meanwhile)
	cancel()
	if err := result(t, ended); !errors.Is(err, context.Canceled) {
		t.Errorf("the call ended with %v, want %v", err, context.Canceled)
	}
}

// The cases below have what a program without the client can send.

// manyRequests has answers that only the id tells apart.
func manyRequests(t *testing.T, a notifyAgent) {
	a.hold()
	first, second := a.commit("first with an id"), a.commit("second with an id")
	wait := func(id string, e notify.Edits) string {
		return fmt.Sprintf(`{"id":%q,"wait":{"site":"%d","from":%d,"through":%d}}`+"\n", id, e.Site, e.From, e.Through)
	}
	both := notify.Edits{Site: first.Site, From: first.From, Through: second.Through}
	c := connect(t, a)
	c.send(wait("both", both) + wait("second", second) + `{"id":"caught","catchUp":{}}` + "\n" + wait("", second) + `{"id":"ready","ready":{}}` + "\n")
	hears := func(count int) (lines []string) {
		for range count {
			n := c.answer(t)
			lines = append(lines, fmt.Sprintf("%s: %t %t %t %d", n.ID, n.Durable != nil, n.CaughtUp != nil, n.Ready != nil, len(n.Overwritten)))
		}
		slices.Sort(lines)
		return lines
	}
	equal(t, hears(1), []string{"ready: false false true 0"})
	hasOpen(t, a, 4)
	a.overwrite("first with an id", first)
	a.release()
	equal(t, hears(4), []string{": true false false 0", "both: true false false 1", "caught: false true false 0", "second: true false false 0"})
}

func aClosedSide(t *testing.T, a notifyAgent) {
	a.hold()
	e := a.commit("half")
	answered, gone := connect(t, a), connect(t, a)
	for _, c := range []rawConn{answered, gone} {
		// The last request has no newline, as from printf.
		c.send(fmt.Sprintf(`{"wait":{"site":"%d","from":%d,"through":%d}}`, e.Site, e.From, e.Through))
		check(t, <-c.sent)
		check(t, c.Conn.(interface{ CloseWrite() error }).CloseWrite())
	}
	hasOpen(t, a, 2)
	gone.Close()
	hasOpen(t, a, 1)
	a.release()
	n := answered.answer(t)
	equal(t, *n.Durable, e.Through)
}

func theProtocol(t *testing.T, a notifyAgent) {
	a.hold()
	defer a.release()
	state, err := a.state(t.Context())
	check(t, err)
	longest := strings.Repeat("x", maxID)
	for _, c := range []struct {
		request, reason, id string
		closes              bool
	}{
		{"{", "InvalidRequest", "", true},
		{strings.Repeat("x", maxLine+1), "InvalidRequest", "", true},
		{`{"id":"7","other":{}}`, "InvalidRequest", "7", true},
		{`{"id":"` + longest + `","other":{}}`, "InvalidRequest", longest, true},
		{`{"id":"` + strings.Repeat(`\u0078`, maxID) + `","other":{}}`, "InvalidRequest", longest, true},
		{`{"id":"` + longest + `x","ready":{}}`, "InvalidRequest", "", true},
		{`{"id":"` + strings.Repeat("é", maxID/2+1) + `","ready":{}}`, "InvalidRequest", "", true},
		{strings.Repeat(`{"id":"7","catchUp":{}}`+"\n", maxRequests) + `{"id":"8","ready":{}}`, "TooManyRequests", "8", true},
		{`{"id":"7","wait":{"site":"a","from":0,"through":1}}`, "InvalidRequest", "7", false},
		{`{"id":"7","wait":{"site":"12","from":0,"through":1}}`, "SiteChanged", "7", false},
		{`{"id":"","wait":{"site":"12","from":0,"through":1}}`, "SiteChanged", "", false},
		{fmt.Sprintf(`{"wait":{"site":"%d","from":2,"through":1}}`, state.Site), "InvalidRequest", "", false},
		{fmt.Sprintf(`{"wait":{"site":"%d","from":-1,"through":0}}`, state.Site), "InvalidRequest", "", false},
	} {
		what := fmt.Sprintf("%.60q gives ", c.request)
		conn := connect(t, a)
		conn.send(c.request + "\n")
		n := conn.answer(t)
		equal(t, what+n.Error.Reason+" "+n.ID, what+c.reason+" "+c.id)
		equal(t, n.Error.Message != "", true)
		if c.closes {
			if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("%s, and the connection stays open", what)
			}
		}
		conn.Close()
	}

	hasOpen(t, a, 0)
	var conns []rawConn
	for range maxClients {
		conns = append(conns, connect(t, a))
	}
	refusedFor(t, result(t, call(t, a.client().Ready)), "TooManyClients")
	for _, c := range conns {
		c.Close()
	}
	// The agent notices the ends of the connections one by one.
	eventually(t, "the agent has room again", func() bool { return a.client().Ready(t.Context()) == nil })
}

// aCatchUpWithoutTheSchema is the last case, because the schema of the real
// agent does not go back.
func aCatchUpWithoutTheSchema(t *testing.T, a notifyAgent) {
	a.needSchema()
	refusedFor(t, result(t, call(t, a.client().Ready)), "WaitingForSchema")
	ended := call(t, a.client().CatchUp)
	hasOpen(t, a, 1)
	select {
	case err := <-ended:
		t.Fatalf("the call ended with %v, and the copy lacks a row", err)
	case <-time.After(300 * time.Millisecond): // the time for a wrong answer to show itself
	}
	a.takeSchema()
	check(t, result(t, ended))
	eventually(t, "the copy is ready", func() bool { return a.client().Ready(t.Context()) == nil })
}

// rawConn is a connection of a program that has no client.
type rawConn struct {
	net.Conn
	lines *bufio.Reader
	sent  chan error
}

// connect returns after the first line, so the agent has the connection.
func connect(t *testing.T, a notifyAgent) rawConn {
	t.Helper()
	conn, err := a.dial(t.Context())
	check(t, err)
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(within))
	c := rawConn{conn, bufio.NewReader(conn), make(chan error, 1)}
	line, err := c.lines.ReadString('\n')
	check(t, err)
	if !strings.HasPrefix(line, `{"changed":`) {
		t.Fatalf("a connection starts with %q, want a line about the state", line)
	}
	return c
}

// send does not wait, because the agent can end the connection before it has
// everything.
func (c rawConn) send(text string) {
	go func() {
		_, err := c.Conn.Write([]byte(text))
		c.sent <- err
	}()
}

// answer gives the next line that is not about a change.
func (c rawConn) answer(t *testing.T) notice {
	t.Helper()
	for {
		line, err := c.lines.ReadBytes('\n')
		check(t, err)
		var n notice
		check(t, json.Unmarshal(line, &n))
		if n.Changed == nil {
			return n
		}
	}
}
