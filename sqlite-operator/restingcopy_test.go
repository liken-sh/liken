package main

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func (m *machine) rests() bool {
	var at atomic.Bool
	done := make(chan struct{})
	m.ask(func(l *live) error {
		at.Store(l.restAt.IsZero() && l.gate.restAt.IsZero())
		close(done)
		return nil
	})
	select {
	case <-done:
		return at.Load()
	case <-time.After(time.Second):
		return false // It is not open, or busy.
	}
}

// TestCopiesAtRestFindTheirDifference has two copies that gave back the memory
// of their comparisons, and then differ in a few rows.
func TestCopiesAtRestFindTheirDifference(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	a.set("before", 1)
	b.sees("before", 1)
	eventually(t, "both copies rest", func() bool { return a.rests() && b.rests() })
	w.net.split([]string{"a-keeper"}, []string{"b-keeper"}, true)
	a.set("of a", 2)
	b.set("of b", 3)
	eventually(t, "both copies rest without a link", func() bool { return a.rests() && b.rests() })
	w.net.split([]string{"a-keeper"}, []string{"b-keeper"}, false)
	a.sees("of b", 3)
	b.sees("of a", 2)
	eventually(t, "both copies rest again", func() bool { return a.rests() && b.rests() })
	quiet := b.openFiles()
	looked := make(chan error, 1)
	b.ask(func(l *live) error { // No event of the logic, as when the agent counts.
		looked <- l.gate.View(func(replica.Tx) error { return nil })
		return nil
	})
	check(t, <-looked)
	eventually(t, "its connections close", func() bool { return b.openFiles() == quiet })
	a.notify().durable(a.set("after the rest", 4))
}

// openFiles counts the descriptors of the copy in this process.
func (m *machine) openFiles() (n int) {
	links, err := os.ReadDir("/proc/self/fd")
	check(m.w.t, err)
	for _, link := range links {
		if name, _ := os.Readlink("/proc/self/fd/" + link.Name()); strings.HasPrefix(name, m.copyDir()+"/"+store.FileName) {
			n++
		}
	}
	return n
}
