package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/sqlite-operator/mounts"
)

const otherUID = "22222222-2222-4333-8444-555555555555"

// aRecord is what the plugin writes about a mount.
func aRecord(pod string) []byte {
	return []byte(`{"UID":"` + databaseUID + `","Namespace":"test","Pod":"` + pod + `","PodUID":"` + pod + `"}`)
}

func (m *machine) stranded() bool {
	a := m.agent.Load()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stranded()
}

func (m *machine) hasKept(count int) bool {
	kept, err := filepath.Glob(m.path("state/kept/*." + databaseUID + ".deleted"))
	check(m.w.t, err)
	return len(kept) == count
}

// TestADatabaseThatIsMadeAgainWhileANodeIsOff has a pod that no list of pods
// has, because somebody deleted it by force. It runs, and the node is cut off.
func TestADatabaseThatIsMadeAgainWhileANodeIsOff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// hold makes the copy a mounted one, until the end.
		hold func(t *testing.T, m *machine) (end func())
	}{
		{"with the record of the plugin", func(t *testing.T, m *machine) func() {
			record := m.path("state/mounts/one.json")
			check(t, os.WriteFile(record, aRecord("one"), 0o600))
			return func() { check(t, os.Remove(record)) }
		}},
		{"with a mount that has no record", func(t *testing.T, m *machine) func() {
			dir, err := identityAt(m.copyDir())
			check(t, err)
			lock, err := lockCopy(m.path("state"), dir, shared)
			check(t, err)
			return func() { check(t, lock.Close()) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "a-keeper", "b-keeper")
			a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
			a.start().use()
			b.start().use()
			a.set("old", 1)
			b.sees("old", 1)
			end := tc.hold(t, a)
			a.stop()

			w.api.remove("databases", "progress")
			eventually(t, "b set its copy aside", func() bool { return b.hasKept(1) })
			again := aDatabase(firstSchema)
			again.UID = types.UID(otherUID)
			w.api.put("databases", again)

			a.start()
			eventually(t, "a keeps the copy that a pod has", a.stranded)
			equal(t, strings.Contains(a.scrape(), "sqlite_copies_without_database 1"), true)
			a.set("after", 2) // The pod goes on in the same files.
			a.sees("after", 2)
			equal(t, a.hasKept(0), true)
			asks := a.notify()
			eventually(t, "the programs learn it", func() bool {
				asks.send(`{"ready":{}}`)
				n := asks.answer()
				return !*n.Ready && n.Reason == databaseGone
			})
			eventually(t, "the new Database mounts next to it", func() bool { return a.mount(0) == nil })
			_, err := os.Stat(a.path("state/copies/" + otherUID + "/database.sqlite"))
			check(t, err)
			equal(t, a.hasKept(0), true)

			a.program.kill()
			end()
			eventually(t, "the files go after the unmount", func() bool { return a.hasKept(1) && !a.stranded() })
		})
	}
}

func TestThePodLearnsThatItsDatabaseIsGone(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	check(t, os.WriteFile(a.path("state/mounts/one.json"), aRecord("one"), 0o600))
	eventually(t, "the agent has the record", func() bool { return a.agent.Load().recorded(mustUID(databaseUID)) })
	w.api.remove("databases", "progress")
	w.api.hasEvent(t, "Pod", "one", podStranded)
}

// TestAMountThatIsUnderWay has the record of one pod, and another pod whose
// mount the agent just answered.
func TestAMountThatIsUnderWay(t *testing.T) {
	w := newWorld(t, "a-keeper")
	w.pace.Asked = time.Hour
	a := w.nodes["a-keeper"]
	a.start().use()
	record := a.path("state/mounts/one.json")
	check(t, os.WriteFile(record, aRecord("one"), 0o600))
	agent := a.agent.Load()
	eventually(t, "the agent has the record", func() bool { return agent.recorded(mustUID(databaseUID)) })
	check(t, os.Remove(record))
	eventually(t, "the record is gone", func() bool { return !agent.recorded(mustUID(databaseUID)) })
	agent.mu.Lock()
	d := agent.databases[mustUID(databaseUID)]
	agent.mu.Unlock()
	agent.gaveUp(d, "pod", time.Now()) // This one is an earlier mount of the pod.
	w.api.remove("databases", "progress")
	eventually(t, "the copy waits for the other pod", a.stranded)
	check(t, os.WriteFile(record, aRecord("pod"), 0o600))
	eventually(t, "the agent has its record", func() bool { return agent.recorded(mustUID(databaseUID)) })
	check(t, os.Remove(record))
	eventually(t, "the files go after its unmount", func() bool { return a.hasKept(1) })
}

// TestNoMountWhileTheDatabaseIsBeingDeleted has a copy on the node already. The
// operator counts the pods and then removes the finalizer.
func TestNoMountWhileTheDatabaseIsBeingDeleted(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	d := aDatabase(firstSchema)
	d.DeletionTimestamp, d.Finalizers = new(meta.Now()), []string{"example.com/finalizer"}
	w.api.put("databases", d)
	eventually(t, "the mount is refused", func() bool {
		err := a.mount(0)
		return err != nil && strings.Contains(err.Error(), mounts.BeingDeleted)
	})
}

// recorded reports whether the plugin has a record of a mount of the copy.
func (a *nodeAgent) recorded(u uid) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mounted[u]
}
