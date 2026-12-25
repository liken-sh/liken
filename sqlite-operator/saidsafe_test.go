package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// lateWrites are status writes with SafeToRemove True. The agent hears that they
// failed, and the API server gets them later.
type lateWrites struct {
	api     *controlPlane
	waiting []*unstructured.Unstructured // the lock of api guards it
}

// holdTrue begins to hold them.
func (c *controlPlane) holdTrue() *lateWrites {
	l := &lateWrites{api: c}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hold = func(resource string, u *unstructured.Unstructured) bool {
		list, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
		for _, one := range list {
			if o := one.(map[string]any); resource == "databasecopies" && o["type"] == sqlite.SafeToRemove && o["status"] == "True" {
				l.waiting = append(l.waiting, u)
				return true
			}
		}
		return false
	}
	return l
}

func (l *lateWrites) count() int {
	l.api.mu.Lock()
	defer l.api.mu.Unlock()
	return len(l.waiting)
}

// arrive gives them to the API server, which refuses an old version.
func (l *lateWrites) arrive() (taken int) {
	l.api.mu.Lock()
	defer l.api.mu.Unlock()
	l.api.hold = nil
	for _, u := range l.waiting {
		if old := l.api.objects["databasecopies"][u.GetName()]; old != nil && old.GetResourceVersion() == u.GetResourceVersion() {
			next := old.DeepCopy()
			next.Object["status"] = u.Object["status"]
			l.api.save("databasecopies", next, false)
			taken++
		}
	}
	return taken
}

// saysSafe is what a person reads.
func (m *machine) saysSafe() bool {
	c, _ := conditions.Find(m.api.copies(m.w.t)[m.name].Status.Conditions, sqlite.SafeToRemove)
	return c.Status == conditions.True
}

// writesAlone lets a pod mount the copy and make an edit that no other node has. The
// machine can die at any moment after that.
func (m *machine) writesAlone(t *testing.T, id string) {
	t.Helper()
	eventually(t, m.name+" mounts", func() bool { return m.mount(0) == nil })
	equal(t, m.saysSafe(), false)
	check(t, os.WriteFile(m.path("state/mounts/two.json"), aRecord("pod"), 0o600))
	m.set(id, 1)
	for range 50 {
		equal(t, m.saysSafe(), false)
		time.Sleep(2 * time.Millisecond)
	}
}

// aSafeCopy has a node whose object says SafeToRemove.
func aSafeCopy(t *testing.T, status time.Duration) (*world, *machine) {
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.pace.Status = status
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	a := w.nodes["a"]
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, true)
	return w, a
}

// TestSafeToRemoveBeforeAWrite reads the object at the moment at which the machine
// could die. A person would erase the disk when it said True.
func TestSafeToRemoveBeforeAWrite(t *testing.T) {
	t.Parallel()
	t.Run("the pause between two reports is long", func(t *testing.T) {
		_, a := aSafeCopy(t, time.Second)
		a.writesAlone(t, "only-on-a")
	})
	t.Run("the API server is away", func(t *testing.T) {
		w, a := aSafeCopy(t, quick.Status)
		w.api.setAway(true)
		equal(t, strings.HasPrefix(a.mount(0).Error(), mounts.StillSafeToRemove), true)
		a.set("of an open program", 1) // It goes on.
		w.api.setAway(false)
		a.writesAlone(t, "only-on-a")
		// The object says False now, so the next pod needs no API server.
		w.api.setAway(true)
		check(t, a.mount(0))
		w.api.setAway(false)
	})
	t.Run("an agent that starts again knows what the object says", func(t *testing.T) {
		w, a := aSafeCopy(t, quick.Status)
		w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false)
		for i := range 4 {
			a.hasCondition(sqlite.SafeToRemove, "True", "")
			a.stop()
			a.start()
			eventually(t, "the agent is ready", func() bool { return a.agentReady() == nil })
			read := &a.agent.Load().cluster.read
			eventually(t, "the agent has read the objects", func() bool { return read.databases.Load() && read.copies.Load() })
			time.Sleep(time.Duration(i) * 20 * time.Millisecond) // It reports False, and then True again.
			w.api.setAway(true)
			if err := a.mount(0); err == nil {
				equal(t, a.saysSafe(), false)
			} else {
				equal(t, strings.HasPrefix(err.Error(), mounts.StillSafeToRemove), true)
			}
			w.api.setAway(false)
		}
	})
	t.Run("the machine started again, and its pods are not back", func(t *testing.T) {
		w, a := aSafeCopy(t, quick.Status)
		w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false)
		a.writesAlone(t, "before")
		a.stop()
		check(t, os.Remove(a.path("state/mounts/two.json"))) // The plugin finds no mount.
		a.boot = "boot-2"
		check(t, os.RemoveAll(a.path("run")))
		a.start()
		a.hasCondition(sqlite.SafeToRemove, "True", "")
		w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, true)
		a.writesAlone(t, "after")
	})
}

// TestATrueThatArrivesLate has a write whose answer never came. The API server can
// take it after the mount.
func TestATrueThatArrivesLate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		restarts bool // the agent ends between its note and the answer
	}{
		{"the agent goes on", false},
		{"the agent starts again", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "a", "b-keeper", "c-keeper")
			late := w.api.holdTrue()
			for _, m := range w.nodes {
				m.start().use()
			}
			a := w.nodes["a"]
			eventually(t, "the agent wrote a True", func() bool { return late.count() > 0 && a.agent.Load().state.readSaidSafe(mustUID(databaseUID)).Said })
			if tc.restarts {
				a.stop()
				a.start()
			}
			equal(t, a.saysSafe(), false)
			w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, true)
			eventually(t, "a mounts", func() bool { return a.mount(0) == nil })
			equal(t, late.arrive(), 0)
			a.writesAlone(t, "only-on-a")
		})
	}
}

// TestAMountAndATrueAtTheSameTime repeats both orders many times.
func TestAMountAndATrueAtTheSameTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.pace.Status, w.pace.Asked = time.Millisecond, 5*time.Second
	for _, m := range w.nodes {
		m.start().use()
	}
	a := w.nodes["a"]
	d := a.agent.Load().databases[mustUID(databaseUID)]
	for i := range 60 {
		// The last mount was given up.
		a.agent.Load().gaveUp(d, "pod", d.asked("pod"))
		if i%2 == 0 {
			a.hasCondition(sqlite.SafeToRemove, "True", "")
		} else {
			time.Sleep(time.Duration(i*50) * time.Microsecond)
		}
		check(t, a.mount(0))
		for range 10 {
			equal(t, a.saysSafe(), false)
			time.Sleep(500 * time.Microsecond)
		}
	}
}

// asked is when the agent answered a mount.
func (d *database) asked(pod string) time.Time {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	return d.mountAsked[pod]
}

// TestAnAgentThatEndsAfterItsAnswer has a plugin that is slow with its record.
func TestAnAgentThatEndsAfterItsAnswer(t *testing.T) {
	t.Parallel()
	w, a := aSafeCopy(t, quick.Status)
	w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper"}, false)
	w.pace.Asked = within
	a.stop()
	a.start()
	eventually(t, "a mounts", func() bool { return a.mount(0) == nil })
	a.stop()
	a.start()
	eventually(t, "the agent is ready", func() bool { return a.agentReady() == nil })
	eventually(t, "the new agent compared, and could say safe", func() bool {
		agent := a.agent.Load()
		agent.mu.Lock()
		d := agent.databases[mustUID(databaseUID)]
		agent.mu.Unlock()
		return d != nil && len(d.board.read().compared) == 2
	})
	for range 100 {
		equal(t, a.saysSafe(), false)
		time.Sleep(5 * time.Millisecond)
	}
}

// TestAMountBetweenTheReportAndItsNote has a report that found no mount, and a mount
// that was answered before the report noted its True.
func TestAMountBetweenTheReportAndItsNote(t *testing.T) {
	t.Parallel()
	_, a := aSafeCopy(t, quick.Status)
	d := a.agent.Load().databases[mustUID(databaseUID)]
	count := shown{safe: true, safeAt: time.Now()}
	equal(t, d.maySaySafe(&count), true)
	check(t, a.mount(0))
	equal(t, d.maySaySafe(&count), false)
}

// TestEachFalseChangesTheObject writes more often than the time of a condition
// changes. A late True would have a version that still counts otherwise.
func TestEachFalseChangesTheObject(t *testing.T) {
	w := newWorld(t, "a", "b-keeper")
	a := w.nodes["a"]
	a.start().use()
	eventually(t, "the agent sees its object", func() bool { return a.saved().Registered })
	d := a.agent.Load().databases[mustUID(databaseUID)]
	for range 5 {
		before := w.api.copies(t)["a"].Status.Conditions
		done := make(chan error, 1)
		d.safety.takeBack <- done // as a mount does
		check(t, <-done)
		was, _ := conditions.Find(before, sqlite.SafeToRemove)
		is, _ := conditions.Find(w.api.copies(t)["a"].Status.Conditions, sqlite.SafeToRemove)
		equal(t, is.LastTransitionTime.After(was.LastTransitionTime), true)
	}
}

// TestASafetyNoteOnABadDisk has a disk that does not take the note, and one that does not
// give it back. The agent takes the careful side each time.
func TestASafetyNoteOnABadDisk(t *testing.T) {
	a := &nodeAgent{state: newState(t), space: plenty(), cfg: agentConfig{RunDir: t.TempDir(), Pace: quick}, databases: map[uid]*database{}}
	d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
	broken := true
	hookDisk(t, a.state.saved(), func(op, _, _ string, _ int64) error {
		if broken && op == "write" {
			return unix.EIO
		}
		return nil
	})
	equal(t, d.maySaySafe(&shown{safe: true, safeAt: time.Now()}), false)
	broken = false
	equal(t, d.maySaySafe(&shown{safe: true, safeAt: time.Now()}), true)
	check(t, os.WriteFile(a.state.saidSafeFile(d.uid), []byte("{"), 0o600))
	equal(t, a.state.readSaidSafe(d.uid).Said, true) // The object can say it.
}
