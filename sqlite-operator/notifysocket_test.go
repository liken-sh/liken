package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// theIDs has requests that only an id tells apart.
func theIDs(t *testing.T, w *world) {
	a := w.nodes["a"]
	keepers := []string{"b-keeper", "c-keeper", "d-keeper"}
	w.net.split([]string{"a"}, keepers, true)
	s := a.notify()
	first, second := a.set("first-id", 1), a.set("second-id", 1)
	ask := func(id string, site, from, through int64) {
		s.send(fmt.Sprintf(`{"id":%q,"wait":{"site":"%d","from":%d,"through":%d}}`, id, site, from, through))
	}
	ask("both", first.Site, first.From, second.Through)
	ask("second", second.Site, second.From, second.Through)
	s.send(`{"id":"caught","catchUp":{}}`)
	ask("another site", 12, 0, 1)
	n := s.answer()
	equal(t, n.ID, "another site")
	equal(t, n.Error.Reason, "SiteChanged")
	s.send(`{"id":"is it ready","ready":{}}`)
	n = s.answer()
	equal(t, n.ID, "is it ready")
	equal(t, *n.Ready, true)
	w.net.split([]string{"a"}, keepers, false)
	var ids []string
	for range 3 {
		n := s.answer()
		ids = append(ids, fmt.Sprintf("%s %t", n.ID, n.CaughtUp != nil))
	}
	slices.Sort(ids)
	equal(t, ids, []string{"both false", "caught true", "second false"})

	longest := strings.Repeat("x", maxID)
	s.send(fmt.Sprintf(`{"id":%q,"other":{}}`, longest))
	n = s.answer()
	equal(t, n.ID, longest)
	equal(t, n.Error.Reason, "InvalidRequest")
	s = a.notify()
	s.send(fmt.Sprintf(`{"id":%q,"ready":{}}`, longest+"x"))
	n = s.answer()
	equal(t, n.ID, "")
	equal(t, n.Error.Reason, "InvalidRequest")
}

// programs is how many connections notify.sock has.
func (m *machine) programs() int {
	agent := m.agent.Load()
	agent.mu.Lock()
	h := agent.databases[mustUID(databaseUID)].hub
	agent.mu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func aHalfClosedConnection(t *testing.T, w *world) {
	a := w.nodes["a"]
	keepers := []string{"b-keeper", "c-keeper", "d-keeper"}
	eventually(t, "the programs of the other cases are gone", func() bool { return a.programs() == 0 })
	w.net.split([]string{"a"}, keepers, true)
	answered, gone := a.notify(), a.notify()
	e := a.set("half", 1)
	for _, s := range []*socket{answered, gone} {
		// The last request has no newline, as from printf.
		_, err := fmt.Fprintf(s.conn, `{"wait":{"site":"%d","from":%d,"through":%d}}`, e.Site, e.From, e.Through)
		check(t, err)
		check(t, s.conn.(*net.UnixConn).CloseWrite())
	}
	answered.staysOpen("no keeper is in reach")
	equal(t, a.programs(), 2)
	gone.conn.Close()
	eventually(t, "the agent notices the one that closed both sides", func() bool { return a.programs() == 1 })
	eventually(t, "the copy forgets its wait", func() bool { return a.waits() == 1 })
	w.net.split([]string{"a"}, keepers, false)
	equal(t, *answered.isDurable().Durable, e.Through)
	answered.conn.Close()
	eventually(t, "the agent notices the other one", func() bool { return a.programs() == 0 })
}

// waits counts the open waits of the copy. A connection is there before its wait.
func (m *machine) waits() int {
	n := make(chan int, 1)
	m.ask(func(l *live) error { n <- len(l.d.waits); return nil })
	select {
	case open := <-n:
		return open
	case <-time.After(within):
		return -1
	}
}

// waitWithClient is the wait of a program that uses the Go client.
func (m *machine) waitWithClient(t *testing.T, e edits) <-chan error {
	client := notify.New(filepath.Join(m.copyDir(), notifySocket))
	return call(t, func(ctx context.Context) error { return client.Wait(ctx, notify.Edits(e)) })
}

// TestAnEditThatNobodyCanName has a lost record that is damaged, so the copy
// knows that an edit is lost and not which one.
func TestAnEditThatNobodyCanName(t *testing.T) {
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.pace.ScrubEach = time.Hour // A scrub would repair the record.
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	a.becomesWhole()
	keepers := []string{"b-keeper", "c-keeper"}
	w.net.split([]string{"a"}, keepers, true)
	lost := a.set("film", 1)
	time.Sleep(3 * time.Millisecond) // so that the other edit is the later one
	b.notify().durable(b.set("film", 2))
	w.net.split([]string{"a"}, keepers, false)
	eventually(t, "a has the lost edit", func() bool { return a.number("SELECT count(*) FROM liken_lost") == 1 })
	eventually(t, "the metric counts it once", func() bool {
		return strings.Contains(a.scrape(), `sqlite_lost_edits_total{database="progress",namespace="test",reason="LostToLaterEdit"} 1`)
	})
	check(t, a.exec("UPDATE liken_lost SET row = x'00'"))
	overwritten, ok := errors.AsType[*notify.OverwrittenError](result(t, a.waitWithClient(t, lost)))
	equal(t, ok, true)
	equal(t, overwritten.Unnamed, 1)
}

// TestANewSiteWhileTheAgentRuns has the ways in which a copy gets a new site
// with no restart. The edits of the wait are then not known to be safe.
func TestANewSiteWhileTheAgentRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	a := w.nodes["a"]
	for _, m := range w.nodes {
		m.start().use()
	}
	a.notify().durable(a.set("before", 1))
	keepers := []string{"b-keeper", "c-keeper"}
	var scenarios []scenario
	for _, tc := range []struct {
		name  string
		cause func()
	}{
		{"an edit of the copy is damaged", func() { a.spoil("before", 666) }},
		{"the change counter went back", func() { check(t, a.exec("UPDATE liken_state SET seq = 0")) }},
	} {
		scenarios = append(scenarios, scenario{tc.name, func(t *testing.T, w *world) {
			a.becomesWhole()
			w.net.split([]string{"a"}, keepers, true)
			agent := a.agent.Load()
			ended := a.waitWithClient(t, a.set(tc.name, 1))
			eventually(t, "the copy has the wait", func() bool { return a.waits() == 1 })
			tc.cause()
			refusedFor(t, result(t, ended), notify.SiteChanged)
			equal(t, a.agent.Load() == agent, true)
			w.net.split([]string{"a"}, keepers, false)
		}})
	}
	w.play(scenarios)
}

func TestTheModeOfASocketFollowsNoLink(t *testing.T) {
	dir := shortDir(t)
	other, link, socket := filepath.Join(dir, "other"), filepath.Join(dir, "link"), filepath.Join(dir, "socket")
	check(t, os.WriteFile(other, nil, 0o600))
	check(t, os.Symlink(other, link))
	equal(t, openToAll(link) != nil, true)
	info, err := os.Stat(other)
	check(t, err)
	equal(t, info.Mode().Perm(), os.FileMode(0o600))
	equal(t, openToAll(other) != nil, true) // It is no socket.
	info, err = os.Stat(other)
	check(t, err)
	equal(t, info.Mode().Perm(), os.FileMode(0o600))
	listener, err := net.Listen("unix", socket)
	check(t, err)
	defer listener.Close()
	check(t, openToAll(socket))
	info, err = os.Stat(socket)
	check(t, err)
	equal(t, info.Mode().Perm(), os.FileMode(0o666))
}

func TestAKeyOfEachType(t *testing.T) {
	key := replica.Key{Table: "plays", Values: []replica.Value{
		{Type: replica.Integer, Integer: math.MaxInt64}, {Type: replica.Real, Real: 0.5}, {Type: replica.Blob, Bytes: []byte{0, 0xff}}, {Type: replica.Text, Bytes: []byte("one")}}}
	equal(t, keyStrings(key), []string{"9223372036854775807", "0.5", "00ff", "one"})
}

// TestAWaitForEverythingIsNoCommit has a wait that covers the rows of other nodes and can
// need a comparison. Its time says nothing about how long a commit takes.
func TestAWaitForEverythingIsNoCommit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	a, c := w.nodes["a"], w.nodes["c-keeper"]
	e := a.set("own", 1)
	asks := a.notify()
	asks.durable(e)
	c.set("foreign", 2)
	a.sees("foreign", 2)
	e.From = e.Through
	asks.durable(e)
	const one = `sqlite_commit_to_durable_seconds_count{database="progress",namespace="test"} 1`
	eventually(t, "only the commit counts", func() bool { return strings.Contains(a.scrape(), one) })
}
