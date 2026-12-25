package main

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// staysUnsafe reads the object for a time.
func (m *machine) staysUnsafe(t *testing.T, long time.Duration) {
	t.Helper()
	for end := time.Now().Add(long); time.Now().Before(end); time.Sleep(time.Millisecond) {
		equal(t, m.saysSafe(), false)
	}
}

// TestACountFromBeforeAPod has a pod that mounts, writes, and ends before the copy counts
// again. SafeToRemove can only come from a count that began after the pod.
func TestACountFromBeforeAPod(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// slow keeps the copy from counting until the function that it returns.
		slow func(m *machine) (counts func())
	}{
		{"the copy is busy", func(m *machine) func() {
			inside, busy := make(chan struct{}), make(chan struct{})
			go m.ask(func(*live) error { close(inside); <-busy; return nil })
			<-inside
			return func() { close(busy) }
		}},
		{"the next count is due later", func(m *machine) func() {
			late := func(until time.Duration) {
				done := make(chan struct{})
				m.ask(func(l *live) error { l.measureAt = time.Now().Add(until); close(done); return nil })
				<-done
			}
			late(time.Hour)
			return func() { late(0) }
		}},
		{"a count that began before the pod ends after it", func(m *machine) func() {
			began := time.Now()
			inside, busy := make(chan struct{}), make(chan struct{})
			go m.ask(func(*live) error { close(inside); <-busy; return nil })
			<-inside
			d := m.agent.Load().databases[mustUID(databaseUID)]
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-stop:
						return
					case <-time.After(time.Millisecond):
						d.board.update(func(s *shown) { s.safe, s.safeAt, s.mounted, s.unsent = true, began, false, replica.Unsent{} })
						nudge(d.publish)
					}
				}
			}()
			return func() { close(stop); close(busy) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, a := aSafeCopy(t, time.Millisecond)
			counts := sync.OnceFunc(tc.slow(a))
			defer counts()
			check(t, a.mount(0))
			check(t, os.WriteFile(a.path("state/mounts/two.json"), aRecord("pod"), 0o600))
			a.set("only-on-a", 1)
			d := a.agent.Load().databases[mustUID(databaseUID)]
			eventually(t, "the record is read", func() bool { return d.asked("pod").IsZero() })
			check(t, os.Remove(a.path("state/mounts/two.json")))
			a.staysUnsafe(t, measureEach/3)
			counts()
			a.staysUnsafe(t, measureEach/3)
			w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false)
			a.hasCondition("SafeToRemove", "True", "")
		})
	}
}

// TestAPodThatTheAgentCannotSee has a mount whose record does not say so. What nobody can
// read counts as a pod that writes.
func TestAPodThatTheAgentCannotSee(t *testing.T) {
	t.Parallel()
	const name = "state/mounts/two.json"
	guard := func(t *testing.T, a *machine) (free func()) {
		id, err := identityAt(a.copyDir())
		check(t, err)
		h := &holds{state: a.path("state")}
		check(t, h.guard("target", id))
		return h.close
	}
	for _, tc := range []struct {
		name string
		hide func(t *testing.T, a *machine) (ends func())
	}{
		{"the disk does not give the record for a moment", func(t *testing.T, a *machine) func() {
			check(t, os.WriteFile(a.path("state/mounts/.pending"), aRecord("pod"), 0o000))
			check(t, os.Rename(a.path("state/mounts/.pending"), a.path(name)))
			return func() {
				check(t, os.Chmod(a.path(name), 0o600))
				a.staysUnsafe(t, measureEach/3)
				check(t, os.Remove(a.path(name)))
			}
		}},
		{"the record is no record", func(t *testing.T, a *machine) func() {
			check(t, os.WriteFile(a.path(name), []byte("{"), 0o600))
			return func() { check(t, os.Remove(a.path(name))) }
		}},
		{"only the plugin knows it", guard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, a := aSafeCopy(t, time.Millisecond)
			w.pace.Asked = 50 * time.Millisecond
			w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false) // Every row is on the other nodes.
			check(t, a.mount(0))
			ends := tc.hide(t, a)
			a.set("while a pod has it", 1)
			a.staysUnsafe(t, 2*measureEach) // So at least one new count comes.
			agent := a.agent.Load()
			agent.mu.Lock()
			used := agent.inUse(agent.databases[mustUID(databaseUID)]) // Or a deletion would move the files.
			agent.mu.Unlock()
			equal(t, used, true)
			ends()
			a.hasCondition("SafeToRemove", "True", "")
		})
	}
}
