package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// keeperSays asks as the probe of a keeper on this node does.
func (m *machine) keeperSays() error {
	conn, err := net.DialTimeout("unix", filepath.Join(m.copyDir(), notifySocket), time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	return keeperReady(conn)
}

func (m *machine) keeperBecomesReady() {
	m.w.t.Helper()
	eventually(m.w.t, "the keeper of "+m.name+" is ready", func() bool { return m.keeperSays() == nil })
}

// keeperWaits looks for a moment, because nothing announces that nothing happens.
func (m *machine) keeperWaits(words string) {
	m.w.t.Helper()
	err := errors.New("")
	eventually(m.w.t, "the keeper of "+m.name+" says "+words, func() bool {
		err = m.keeperSays()
		return err != nil && strings.Contains(err.Error(), words)
	})
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if m.keeperSays() == nil {
			m.w.t.Fatalf("the keeper of %s is ready, after %v", m.name, err)
		}
	}
}

// TestTheKeepersOfANewDatabase has only empty copies, and none may wait for another in
// a circle.
func TestTheKeepersOfANewDatabase(t *testing.T) {
	t.Parallel()
	for _, names := range [][]string{{"a-keeper"}, {"a-keeper", "b"}, {"a-keeper", "b-keeper"}, {"a-keeper", "b-keeper", "c-keeper", "d"}} {
		t.Run(fmt.Sprint(names), func(t *testing.T) {
			w := newWorld(t, names...)
			d := aDatabase(firstSchema)
			d.Spec.Durable.Copies = int32(min(2, strings.Count(fmt.Sprint(names), "-keeper")))
			w.api.put("databases", d)
			for _, m := range w.nodes {
				m.start()
			}
			for _, m := range w.nodes {
				m.use()
				m.keeperBecomesReady()
			}
		})
	}
}

// TestAKeeperBesideANodeThatIsAway has two durable nodes, so an edit can be on the one
// that is away.
func TestAKeeperBesideANodeThatIsAway(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
		m.keeperBecomesReady()
	}
	b.stop()
	for range 15 { // It caught up once, so a short absence changes nothing.
		check(t, a.keeperSays())
		time.Sleep(20 * time.Millisecond)
	}
	a.stop()
	a.start()
	a.keeperWaits("b-keeper")
	a.hasCondition(sqlite.CaughtUp, "False", "b-keeper")
	b.start()
	a.keeperBecomesReady()
	b.keeperBecomesReady()
	a.hasCondition(sqlite.CaughtUp, "True", "")
}

// TestAKeeperAfterADamagedFile has a copy that was filled again, and sees only one of
// the two nodes that together have every durable edit. The budget would let both go
// when this keeper were ready.
func TestAKeeperAfterADamagedFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
	a, b, c := w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	free := &atomic.Int64{}
	free.Store(math.MaxInt64 / 2)
	b.free = func(string) (int64, error) { return free.Load(), nil }
	b.reserve = 1 // More would be enough for this small file.
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.keeperBecomesReady()
	}
	b.stop()
	b.breakHeader()
	free.Store(0)
	b.start()
	b.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
	w.net.split([]string{"b-keeper"}, []string{"c-keeper"}, true)
	a.notify().durable(a.set("durable-on-a-and-c", 7))
	c.stop()
	free.Store(math.MaxInt64 / 2)
	b.hasCondition(sqlite.Ready, "True", "")
	b.keeperWaits("c-keeper")

	w.net.split([]string{"b-keeper"}, []string{"c-keeper"}, false)
	c.start()
	b.keeperBecomesReady()
	b.sees("durable-on-a-and-c", 7)
}

// copyState leaves out the sockets.
func copyState(t *testing.T, to, from string) {
	check(t, filepath.WalkDir(from, func(path string, e fs.DirEntry, err error) error {
		name, _ := filepath.Rel(from, path)
		switch {
		case err != nil:
			return err
		case e.IsDir():
			return os.MkdirAll(filepath.Join(to, name), 0o755)
		case !e.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, name), data, 0o666)
	}))
}

// TestTheKeepersAfterARestore has the images of the machines from before the last
// edits. When every node goes back, no keeper may wait for another in a circle. When
// only one does, its keeper waits for the others, although its own notes say that the
// copy is whole.
func TestTheKeepersAfterARestore(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		names    []string
		copies   int32
		restored []string
		last     int // what the last edit is after it
	}{
		{[]string{"a-keeper"}, 1, []string{"a-keeper"}, -1},
		{[]string{"a-keeper", "b-keeper"}, 2, []string{"a-keeper", "b-keeper"}, -1},
		{[]string{"a-keeper", "b-keeper", "c-keeper"}, 2, []string{"a-keeper", "b-keeper", "c-keeper"}, -1},
		{[]string{"a-keeper", "b-keeper", "c-keeper"}, 2, []string{"b-keeper"}, 2},
	} {
		t.Run(fmt.Sprint(len(tc.names), " nodes, restored ", len(tc.restored)), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, tc.names...)
			d := aDatabase(firstSchema)
			d.Spec.Durable.Copies = tc.copies
			w.api.put("databases", d)
			for _, m := range w.nodes {
				m.start().use()
			}
			a := w.nodes["a-keeper"]
			a.notify().durable(a.set("before", 1))
			for _, m := range w.nodes {
				m.sees("before", 1)
				m.keeperBecomesReady()
			}
			for _, m := range w.nodes {
				m.stop()
			}
			images := map[string]string{}
			for _, name := range tc.restored {
				images[name] = t.TempDir()
				copyState(t, images[name], w.nodes[name].path("state"))
			}
			for _, m := range w.nodes {
				m.start()
			}
			a.notify().durable(a.set("last", 2))
			for _, m := range w.nodes {
				m.sees("last", 2)
			}
			for _, m := range w.nodes {
				m.stop()
			}
			for name, image := range images {
				m := w.nodes[name]
				check(t, os.RemoveAll(m.path("state")))
				check(t, os.RemoveAll(m.path("run")))
				check(t, os.Mkdir(m.path("run"), 0o755))
				copyState(t, m.path("state"), image)
				m.boot += "+"
				m.start().use()
			}
			if len(tc.restored) < len(tc.names) {
				w.nodes["b-keeper"].keeperWaits("a-keeper")
			}
			for _, m := range w.nodes {
				if images[m.name] == "" {
					m.start()
				}
			}
			for _, m := range w.nodes {
				m.keeperBecomesReady()
				equal(t, m.position("before"), 1)
				equal(t, m.position("last"), tc.last)
			}
		})
	}
}
