package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func (c *controlPlane) hasEvent(t testing.TB, kind, name, reason string) {
	t.Helper()
	eventually(t, kind+" "+name+" has the Event "+reason, func() bool {
		for _, e := range c.events.About(kind, name) {
			if e.Reason == reason {
				return true
			}
		}
		return false
	})
}

// comesBack deletes the DatabaseCopy and waits for the next one.
func (m *machine) comesBack(reason string) {
	t := m.w.t
	t.Helper()
	old := m.api.copies(t)[m.name]
	m.api.remove("databasecopies", old.Name)
	eventually(t, m.name+" has a DatabaseCopy again", func() bool {
		next, exists := m.api.copies(t)[m.name]
		return exists && next.ResourceVersion != old.ResourceVersion
	})
	m.api.hasEvent(t, "DatabaseCopy", old.Name, reason)
}

// aRemovedCopy deletes a DatabaseCopy in each case, and only the last one
// takes the copy off the node.
func aRemovedCopy(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	b.comesBack(copyDurable)
	b.becomesWhole()

	record := a.path("state/mounts/two.json")
	check(t, os.WriteFile(record, aRecord("pod"), 0o600))
	a.hasCondition(sqlite.SafeToRemove, "False", sqlite.Mounted)
	a.comesBack(copyMounted)
	check(t, os.Remove(record))

	keepers := []string{"b-keeper", "c-keeper", "d-keeper"}
	w.net.split([]string{"a"}, keepers, true)
	a.set("only-on-a", 1)
	a.hasCondition(sqlite.SafeToRemove, "False", "NotHeldElsewhere")
	a.comesBack(copyNotSafe)
	w.net.split([]string{"a"}, keepers, false)
	a.hasCondition(sqlite.SafeToRemove, "True", "")

	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	w.api.hasEvent(t, "Database", "progress", copyRemoved)
	eventually(t, "the files are in kept", func() bool {
		kept, _ := os.ReadDir(a.path("state/kept"))
		_, err := os.Stat(a.copyDir())
		return len(kept) == 1 && strings.HasSuffix(kept[0].Name(), ".removed") && os.IsNotExist(err)
	})
	_, exists := w.api.copies(t)["a"]
	equal(t, exists, false)
	eventually(t, "b forgets the copy", func() bool { _, listed := b.saved().Peers["a"]; return !listed })

	a.use() // A new copy fills from the others.
	a.sees("only-on-a", 1)
	a.becomesWhole()
}

// TestANameThatIsTaken has a Database progress-b on the node keeper, whose
// DatabaseCopy has the name that this copy would get.
func TestANameThatIsTaken(t *testing.T) {
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	other := aReportOf("keeper")
	other.Name = sqlite.CopyName("progress-b", "keeper")
	other.OwnerReferences[0].Name, other.OwnerReferences[0].UID = "progress-b", types.UID("another")
	equal(t, other.Name, sqlite.CopyName("progress", b.name))
	w.api.put("databasecopies", other)
	b.start().use()
	b.hasCondition(sqlite.Ready, "True", "")
	equal(t, w.api.copies(t)[b.name].Name, sqlite.LongCopyName("progress", b.name))
	equal(t, w.api.copies(t)["keeper"].OwnerReferences[0].UID, types.UID("another"))
}

func TestAnAgentMakesNoCopyOfADatabaseThatIsBeingDeleted(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	d := aDatabase(firstSchema)
	now := meta.Now()
	d.DeletionTimestamp, d.Finalizers = &now, []string{mountProtection}
	w.api.put("databases", d)
	b.start()
	eventually(t, "b refuses the mount", func() bool {
		err := b.mount(0)
		return err != nil && strings.Contains(err.Error(), "is being deleted")
	})
	a.set("still", 1)     // The pods that have it go on.
	refused := a.mount(1) // A new one could still have it when the agent takes the copy away.
	equal(t, refused != nil && strings.Contains(refused.Error(), "is being deleted"), true)
}

func keysOf(value string, n int) (keys []replica.Key) {
	for range n {
		keys = append(keys, replica.Key{Table: "t", Values: []replica.Value{{Type: replica.Text, Bytes: []byte(value)}}})
	}
	return keys
}

func TestTheAnswerCountsWhatItDoesNotName(t *testing.T) {
	for _, tc := range []struct {
		name          string
		keys, unnamed int
		want          string
	}{
		{"none", 0, 0, `{"durable":7,"overwritten":[]}`},
		{"the core names no more", 1, 5, `{"durable":7,"overwritten":[{"table":"t","key":["k"]}],"unnamed":5}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equal(t, strings.TrimSpace(string(durableLine("", replica.Answer{Durable: 7, Overwritten: keysOf("k", tc.keys), Unnamed: tc.unnamed}))), tc.want)
		})
	}
	const long = 400
	id := strings.Repeat("\x01", maxID) // Its JSON is the longest.
	line := string(durableLine(id, replica.Answer{Overwritten: keysOf(strings.Repeat("k", 100), long), Unnamed: 3}))
	named := strings.Count(line, `"table"`)
	equal(t, named > 0 && named < long, true)
	equal(t, strings.Contains(line, `"unnamed":`+strconv.Itoa(long-named+3)+`}`), true)
	equal(t, len(line) <= maxLine, true)
}

func TestARepairCountsTheRowsThatItDidNotTake(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   store.Salvaged
		want int
	}{
		{"all are back", store.Salvaged{Rows: 9, Seen: 9}, 0},
		{"two were damaged", store.Salvaged{Rows: 7, Seen: 9}, 2},
		{"one more has an unknown table", store.Salvaged{Rows: 7, Seen: 9, Unknown: 1}, 3},
		{"the count of the keys stopped", store.Salvaged{Rows: 12, Seen: 9}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) { equal(t, salvaged{Salvaged: tc.in}.untaken(), tc.want) })
	}
}

func TestTheEventOfARepair(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   salvaged
		want string
	}{
		{"it read the file", salvaged{Salvaged: store.Salvaged{Rows: 7, Seen: 9}}, "are back: 7. Rows that were found and not taken: 2. The copy asks the other nodes for them. The damaged file stays"},
		{"the time ended", salvaged{Salvaged: store.Salvaged{Stopped: true}}, "stopped to read the file after 10 minutes"},
		{"the file did not open", salvaged{err: errors.New("no header")}, "after a reboot: no header"},
		{"the disk failed", salvaged{Salvaged: store.Salvaged{Rows: 7, Seen: 9}, err: sqlite3.IOERR_READ}, "could not read it whole. Rows that are back: 7."},
		{"a bad disk", salvaged{Salvaged: store.Salvaged{Unreadable: store.Unreadable{Database: 4096, Log: 8192}}}, "could not read: 4096 of the database, 8192 of its log"},
	} {
		t.Run(tc.name, func(t *testing.T) { equal(t, strings.Contains(tc.in.message(), tc.want), true) })
	}
}

// TestAPowerCutWhileACopyGoesAway has the directory in kept/ already, and the
// facts still in their place. Then a backup of the cluster brings the Database
// back.
func TestAPowerCutWhileACopyGoesAway(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	a.becomesWhole()
	a.set("one", 1)
	a.stop()
	check(t, os.Rename(a.copyDir(), a.path("state/kept/1000."+databaseUID+".deleted")))
	w.api.remove("databases", "progress")
	other := aDatabase(firstSchema)
	other.Name, other.UID = "other", otherUID
	w.api.put("databases", other)
	a.start()
	eventually(t, "the facts are gone too", func() bool {
		_, err := os.Stat(state(a.path("state")).savedFile(mustUID(databaseUID)))
		return os.IsNotExist(err)
	})
	equal(t, a.hasKept(1), true)
	w.api.put("databases", aDatabase(firstSchema))
	a.use()
	a.sees("one", 1)
}

// TestAPowerCutWhileOnlyTheCopyGoesAway has a new copy after it, in the same
// boot. Its counter begins at zero, and that is no older file.
func TestAPowerCutWhileOnlyTheCopyGoesAway(t *testing.T) {
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	a.becomesWhole()
	a.notify().durable(a.set("one", 1))
	a.stop()
	check(t, os.Rename(a.copyDir(), a.path("state/kept/1000."+databaseUID+".removed")))
	a.start().use()
	a.sees("one", 1)
	b.sees("one", 1)
	equal(t, w.api.posted("WentBack"), 0)
}

// TestADirectoryThatIsLost has an older copy in kept/, and nobody moved the
// present one there.
func TestADirectoryThatIsLost(t *testing.T) {
	s, u := newState(t), mustUID(databaseUID)
	older := s.kept() + "/1000." + databaseUID + ".removed"
	check(t, os.Mkdir(older, 0o700))
	check(t, os.WriteFile(older+"/database.sqlite", nil, 0o600))
	check(t, s.save(facts{UID: u, Name: "progress", Inode: inodeOf(older) + 1, Registered: true}))
	done, _, err := s.finishRemovals()
	check(t, err)
	equal(t, len(done), 0)
	saved, err := s.load()
	check(t, err)
	equal(t, len(saved), 1)
	equal(t, saved[0].Registered, true)
}

// TestAMountThatFailedHoldsNoCopy has a pod whose mount got an error, and that
// never came back.
func TestAMountThatFailedHoldsNoCopy(t *testing.T) {
	w := newWorld(t, "a-keeper")
	w.pace.Asked = time.Hour
	w.pace.Mount = time.Nanosecond
	a := w.nodes["a-keeper"]
	a.start()
	eventually(t, "the copy opens for too long", func() bool {
		err := a.mount(0)
		return err != nil && strings.Contains(err.Error(), "opening")
	})
	w.api.remove("databases", "progress")
	eventually(t, "the copy goes away", func() bool { return a.hasKept(1) })
}
