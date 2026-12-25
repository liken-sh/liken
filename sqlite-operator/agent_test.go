package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// four starts a node with a copy that is not durable, and three with one that
// is. The Database needs two.
func four(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, "a", "b-keeper", "c-keeper", "d-keeper")
	for _, m := range w.nodes {
		m.start()
	}
	for _, m := range w.nodes {
		m.use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	return w
}

func TestACluster(t *testing.T) {
	t.Parallel()
	four(t).play([]scenario{
		{"a write reaches every node and is safe", aWriteIsSafe},
		{"the agents rest", theAgentsRest},
		{"the reports", theReports},
		{"an eviction and a disk ask for different things", anEviction},
		{"a deleted DatabaseCopy removes a copy that is not needed", aRemovedCopy},
		{"the limits of notify.sock", theLimits},
		{"an answer has the id of its request", theIDs},
		{"a program closes its side after a request", aHalfClosedConnection},
		{"the metrics have names and counts", theMetrics},
		{"a partition heals and both sides know the lost edit", aPartitionHeals},
		{"a catch-up brings what was durable", aCatchUp},
		{"a catch-up needs only an overlap", anOverlap},
		{"a wiped copy that asks does not count", func(t *testing.T, w *world) { aWipedCopy(t, w, "b-keeper") }},
		{"a wiped copy that is asked does not count", func(t *testing.T, w *world) { aWipedCopy(t, w, "c-keeper") }},
		{"an agent restarts while programs write", aRestart},
		{"the agents start without the API server", withoutTheAPIServer},
		{"a damaged file comes back in place", aDamagedFile},
		{"a schema arrives at one agent first", aSchema},
		{"a new node fills before its pod starts", aNewNode},
		{"nobody waits for one that never reads", theSilent},
		{"a deleted Database comes back", aDeletedDatabase},
	})
}

func aWriteIsSafe(t *testing.T, w *world) {
	a := w.nodes["a"]
	waits := a.notify()
	var took []time.Duration
	for i := range 20 {
		e := a.set("first", i)
		began := time.Now()
		equal(t, *waits.durable(e).Durable, e.Through)
		took = append(took, time.Since(began))
	}
	slices.Sort(took)
	t.Logf("from commit to the durable answer: median %s, slowest of %d %s", took[len(took)/2], len(took), took[len(took)-1])
	for _, m := range w.nodes {
		m.sees("first", 19)
	}
}

// theAgentsRest counts what the agents do. A copy whose deadline stays in the
// past never has two equal counts.
func theAgentsRest(t *testing.T, w *world) {
	work := func() (n int64) {
		for _, m := range w.nodes {
			n += m.agent.Load().turns.Load()
		}
		return n
	}
	last := int64(-1)
	eventually(t, "no agent does anything for a while", func() bool {
		now := work()
		if now == last {
			return true
		}
		last = now
		time.Sleep(300 * time.Millisecond) // the time for a loop to show itself
		return false
	})
}

func (m *machine) hasCondition(kind, status, words string) {
	m.w.t.Helper()
	defer func() {
		if m.w.t.Failed() {
			for _, c := range m.api.copies(m.w.t)[m.name].Status.Conditions {
				m.w.t.Logf("%s %s %s: %s", c.Type, c.Status, c.Reason, c.Message)
			}
		}
	}()
	eventually(m.w.t, fmt.Sprintf("%s has %s=%s with %q", m.name, kind, status, words), func() bool {
		return slices.ContainsFunc(m.api.copies(m.w.t)[m.name].Status.Conditions, func(c sqlite.Condition) bool {
			return c.Type == kind && string(c.Status) == status && strings.Contains(c.Reason+" "+c.Message, words)
		})
	})
}

func theReports(t *testing.T, w *world) {
	a := w.nodes["a"]
	a.hasCondition(sqlite.Ready, "True", "")
	a.hasCondition(sqlite.Damaged, "False", "")
	a.hasCondition(sqlite.CaughtUp, "True", "")
	a.hasCondition(sqlite.DiskFull, "False", "")
	eventually(t, "a compared with each node", func() bool {
		list := a.api.copies(t)["a"].Status.Comparisons
		return len(list) == 3 && !slices.ContainsFunc(list, func(c sqlite.Comparison) bool { return !c.Complete })
	})
	equal(t, a.api.copies(t)["a"].OwnerReferences[0].UID, databaseUID)
	// The records of the plugin say which copies a pod can write to.
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	record := a.path("state/mounts/one.json")
	check(t, os.WriteFile(record, []byte(`{"UID":"`+databaseUID+`"}`), 0o600))
	a.hasCondition(sqlite.SafeToRemove, "False", "Mounted")
	check(t, os.Remove(record))
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	reply, err := a.plugin().Release(t.Context(), mounts.ReleaseRequest{DatabaseUID: databaseUID, WaitSeconds: 10})
	check(t, err)
	equal(t, reply.Unsent, 0)
}

func theLimits(t *testing.T, w *world) {
	a := w.nodes["a"]
	for request, reason := range map[string]string{
		"{": "InvalidRequest", `{"other":{}}`: "InvalidRequest", strings.Repeat("x", maxLine+1): "InvalidRequest",
		`{"wait":{"site":"a","from":0,"through":1}}`:         "InvalidRequest",
		`{"wait":{"site":"12","from":0,"through":1}}`:        "SiteChanged",
		strings.Repeat(`{"catchUp":{}}`+"\n", 2*maxRequests): "",
	} {
		s := a.notify()
		if reason == "" {
			w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper", "d-keeper"}, true)
			reason = "TooManyRequests"
		}
		s.conn.Write([]byte(request + "\n")) // The agent can close it before the end.
		n := s.answer()
		if n.Error.Reason != reason || n.Error.Message == "" {
			t.Errorf("%.40s gives %+v, want the reason %s", request, n, reason)
		}
	}
	w.net.split([]string{"a"}, []string{"b-keeper", "c-keeper", "d-keeper"}, false)
}

func aPartitionHeals(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	keepers := []string{"b-keeper", "c-keeper", "d-keeper"}
	w.net.split([]string{"a"}, keepers, true)
	waits := a.notify()
	lost := a.set("film", 1)
	waits.wait(lost)
	time.Sleep(3 * time.Millisecond) // so that the other edit is the later one
	b.notify().durable(b.set("film", 2))
	w.net.split([]string{"a"}, keepers, false)
	n := waits.answer()
	equal(t, *n.Durable, lost.Through)
	equal(t, n.Overwritten, []overwritten{{Table: "plays", Key: []string{"film"}}})
	for name, m := range w.nodes {
		m.sees("film", 2)
		eventually(t, name+" has the lost edit", func() bool {
			return m.number("SELECT count(*) FROM liken_lost WHERE key LIKE '%film%'") == 1
		})
	}
}

func aRestart(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	stopped := make(chan struct{})
	counts := make(chan int, 2)
	for _, m := range []*machine{a, b} {
		go func() {
			for n := 0; ; n++ {
				select {
				case <-stopped:
					counts <- n
					return
				default:
				}
				if _, err := m.trySet(fmt.Sprintf("restart-%s-%d", m.name, n), n); err != nil {
					t.Error(err)
				}
				time.Sleep(time.Millisecond) // As fast as it can only costs time.
			}
		}()
	}
	a.stop()
	a.start()
	eventually(t, "the agent opens the copy again", func() bool { return a.mount(0) == nil })
	close(stopped)
	total := <-counts + <-counts
	for name, m := range w.nodes {
		eventually(t, fmt.Sprintf("%s has all %d rows", name, total), func() bool {
			return m.number("SELECT count(*) FROM plays WHERE id LIKE 'restart-%'") == total
		})
	}
}

func withoutTheAPIServer(t *testing.T, w *world) {
	for _, m := range w.nodes {
		m.stop()
	}
	w.api.setAway(true)
	for _, m := range w.nodes {
		m.start()
	}
	a := w.nodes["a"]
	eventually(t, "a mount is refused", func() bool {
		err := a.mount(1)
		return err != nil && strings.Contains(err.Error(), "has not read the Databases")
	})
	a.notify().durable(a.set("away", 7))
	w.nodes["c-keeper"].sees("away", 7)
	// No list of the DatabaseCopies comes, so the list of the peers has to do.
	asks := a.notify()
	asks.catchUp()
	asks.caughtUp()
	// It knows no Database that is new, so a rollout waits for its watches.
	err := a.agentReady()
	equal(t, err != nil && strings.Contains(err.Error(), "the Databases, the Nodes, the DatabaseCopies"), true)
	w.api.setAway(false)
	// client-go waits before it asks again, and this restart does not.
	for _, m := range w.nodes {
		m.stop()
		m.start()
	}
	eventually(t, "the agent is ready", func() bool { return a.agentReady() == nil })
	w.api.setAway(true)
	eventually(t, "the watches ended", func() bool { return !a.agent.Load().cluster.databases.Ready() })
	check(t, a.agentReady()) // It still serves every copy.
	w.api.setAway(false)
	for _, m := range w.nodes {
		m.stop()
		m.start()
	}
}

// breakHeader makes a file that SQLite refuses.
func (m *machine) breakHeader() {
	t := m.w.t
	t.Helper()
	// A page in the log would hide the damage in the file.
	check(t, m.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	file, err := os.OpenFile(filepath.Join(m.copyDir(), "database.sqlite"), os.O_RDWR, 0)
	check(t, err)
	defer file.Close()
	_, err = file.WriteAt([]byte("this was the header of the file"), 0)
	check(t, err)
}

func aDamagedFile(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	b.stop()
	b.set("only-here", 5) // No other disk has the edit.
	b.breakHeader()
	before := inodeOf(b.copyDir())
	b.start()
	eventually(t, "the copy mounts again", func() bool { return b.mount(1) == nil })
	equal(t, inodeOf(b.copyDir()), before)
	eventually(t, "the DatabaseCopy has an Event about the damage", func() bool {
		for _, e := range w.api.events.List() {
			if e.Reason == "CopyDamaged" && strings.Contains(e.Message, "are back") {
				return true
			}
		}
		return false
	})
	// The program that had the file open goes on with the new contents.
	b.sees("first", 19)
	a.sees("only-here", 5)
	b.notify().durable(b.set("after", 6))
	a.sees("after", 6)
	kept, err := os.ReadDir(b.path("state/kept"))
	check(t, err)
	equal(t, len(kept), 1)
	// Nobody can prove that a file without its header gave everything.
	equal(t, strings.HasSuffix(kept[0].Name(), ".incomplete"), true)
	b.hasCondition(sqlite.SafeToRemove, "False", kept[0].Name())
	check(t, os.RemoveAll(b.path("state/kept/"+kept[0].Name()))) // A person decides.
	b.hasCondition(sqlite.SafeToRemove, "True", "")
	b.becomesWhole()
}

func aSchema(t *testing.T, w *world) {
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	late := newControlPlane(w.root)
	late.put("databases", aDatabase(firstSchema))
	late.put("endpointslices", w.slice())
	for name := range w.nodes {
		late.put("nodes", aNode(name, strings.HasSuffix(name, "-keeper")))
	}
	b.stop()
	b.api = late
	b.start().use()
	b.hasCondition(sqlite.Ready, "True", "")
	w.api.put("databases", aDatabase(nextSchema))
	eventually(t, "a has the new column", func() bool {
		return a.exec("INSERT INTO plays(id, note) VALUES ('schema', 'good')") == nil
	})
	asks := b.notify()
	eventually(t, "b waits for the schema", func() bool {
		asks.send(`{"ready":{}}`)
		n := asks.answer()
		return !*n.Ready && n.Reason == "WaitingForSchema"
	})
	asks.catchUp()
	b.hasCondition(sqlite.CaughtUp, "False", "WaitingForSchema")
	asks.staysOpen("b does not have the column")
	equal(t, b.position("schema"), -1)

	// With d away, the write waits for b, and b can take the row only after
	// the schema. No timer compares in this test.
	w.nodes["d-keeper"].stop()
	writer := a.notify()
	writer.wait(a.set("schema", 3))
	writer.staysOpen("b does not have the column")
	late.put("databases", aDatabase(nextSchema))
	writer.isDurable()
	equal(t, b.position("schema"), 3)
	asks.caughtUp()
	b.hasCondition(sqlite.CaughtUp, "True", "")
	eventually(t, "b is ready", func() bool {
		asks.send(`{"ready":{}}`)
		return *asks.answer().Ready
	})
	w.nodes["d-keeper"].start()
	b.stop()
	b.api = w.api
	b.start()
}

func aNewNode(t *testing.T, w *world) {
	others := []string{"a", "b-keeper", "c-keeper", "d-keeper"}
	e := w.add("e")
	w.net.split([]string{"e"}, others, true)
	e.start()
	eventually(t, "the mount waits for the data", func() bool {
		err := e.mount(1)
		return err != nil && strings.HasPrefix(err.Error(), mounts.StillFilling)
	})
	ctx, cancel := context.WithTimeout(t.Context(), within)
	defer cancel()
	empty, err := e.plugin().Mount(ctx, mounts.MountRequest{Namespace: "test", Database: "progress", PodUID: "pod"})
	check(t, err)
	equal(t, empty.Filling, true)
	w.net.split([]string{"e"}, others, false)
	check(t, e.mount(15))
	full, err := e.plugin().Mount(ctx, mounts.MountRequest{Namespace: "test", Database: "progress", PodUID: "pod"})
	check(t, err)
	equal(t, full.Filling, false)
	e.use()
	equal(t, e.position("first"), 19)
}

// theSilent has a node that stops reading and a program that never reads.
func theSilent(t *testing.T, w *world) {
	stall := make(chan struct{})
	defer close(stall)
	w.net.stall("silent", stall)
	silent := w.add("silent")
	silent.start().use()
	a := w.nodes["a"]
	deaf := a.notify()
	reads := a.notify()
	// Its socket is full after some of the answers.
	deaf.conn.SetWriteDeadline(time.Now().Add(within))
	for range maxRequests {
		if _, err := deaf.conn.Write([]byte(`{"ready":{}}` + "\n")); err != nil {
			break
		}
	}
	var slowest time.Duration
	for i := range 15 {
		check(t, a.exec("INSERT INTO plays(id, position) VALUES (? || hex(randomblob(20000)), 1)", fmt.Sprint(i)))
		began := time.Now()
		reads.durable(a.set("silent", i))
		slowest = max(slowest, time.Since(began))
	}
	t.Logf("the slowest durable answer while two do not read: %s", slowest)
	if slowest > 5*time.Second {
		t.Fatalf("a durable answer took %s", slowest)
	}
	w.nodes["b-keeper"].sees("silent", 14)
}

func aDeletedDatabase(t *testing.T, w *world) {
	a := w.nodes["a"]
	w.api.remove("databases", "progress")
	eventually(t, "the copy is set aside", func() bool {
		kept, _ := filepath.Glob(a.path("state/kept/*." + databaseUID + ".deleted"))
		_, err := os.Stat(a.copyDir())
		return len(kept) == 1 && os.IsNotExist(err)
	})
	w.api.put("databases", aDatabase(nextSchema))
	a.use()
	equal(t, a.position("first"), 19)
}

func (m *machine) scrape() string {
	m.w.t.Helper()
	_, body, err := m.get(m.metricsAddress(), "/metrics")
	check(m.w.t, err)
	return body
}

// get reads a path of a port of the agent.
func (m *machine) get(address, path string) (status int, body string, err error) {
	client := http.Client{Timeout: within, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return m.w.net.dial(ctx, "scraper", address)
		}}}
	reply, err := client.Get("http://agent" + path)
	if err != nil {
		return 0, "", err
	}
	defer reply.Body.Close()
	data, err := io.ReadAll(reply.Body)
	return reply.StatusCode, string(data), err
}

func theMetrics(t *testing.T, w *world) {
	a := w.nodes["a"]
	a.notify().durable(a.set("a-private-key", 73519))
	asks := a.notify()
	asks.catchUp()
	asks.caughtUp() // The links are up.
	var text string
	eventually(t, "the counts are newer than the edits", func() bool {
		text = a.scrape()
		return strings.Contains(text, `sqlite_unsent_edits{database="progress",namespace="test"} 0`)
	})
	for _, want := range []string{
		`sqlite_copy_ready{database="progress",namespace="test"} 1`,
		`sqlite_peer_link_up{peer="b-keeper"}`,
		`sqlite_rows_total{database="progress",direction="sent",namespace="test"}`,
		`sqlite_commit_to_durable_seconds_count{database="progress",namespace="test"}`,
		`sqlite_disk_reserve_bytes`, `liken_build_info`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the metrics have no %s", want)
		}
	}
	// Anybody in the cluster can read the port, so it names no row.
	for _, private := range []string{"a-private-key", "73519", `"plays"`, "position"} {
		if strings.Contains(text, private) {
			t.Errorf("the metrics have %q, which is from a row or a table", private)
		}
	}
	for _, label := range regexp.MustCompile(`([a-z_]+)="`).FindAllStringSubmatch(text, -1) {
		if !slices.Contains([]string{"namespace", "database", "peer", "reason", "kind", "direction", "result", "component", "version", "le", "quantile"}, label[1]) {
			t.Errorf("the metrics have the label %s", label[1])
		}
	}
}
