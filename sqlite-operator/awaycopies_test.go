package main

import (
	"fmt"
	"math/bits"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// aReportOf is the DatabaseCopy of a node whose agent is off.
func aReportOf(node string) sqlite.DatabaseCopy {
	return sqlite.DatabaseCopy{
		TypeMeta: meta.TypeMeta{APIVersion: sqlite.APIVersion, Kind: "DatabaseCopy"},
		ObjectMeta: meta.ObjectMeta{Name: sqlite.CopyName("progress", node), Namespace: "test", OwnerReferences: []meta.OwnerReference{{
			APIVersion: sqlite.APIVersion, Kind: "Database", Name: "progress", UID: databaseUID, Controller: new(true)}}},
		Spec: sqlite.DatabaseCopySpec{Node: node, DatabaseUID: databaseUID},
	}
}

// refuseReports makes the API server refuse every new DatabaseCopy.
func (c *controlPlane) refuseReports(refuse bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refuse = nil
	if refuse {
		c.refuse = func(r *http.Request) bool {
			return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/databasecopies")
		}
	}
}

// TestAMachineThatIsOff has three durable nodes, and a fourth that is off in
// every case. The Database needs two copies, so three of four would have to
// be whole before any new one is.
func TestAMachineThatIsOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper", "c-keeper", "off-keeper")
	on := []*machine{w.nodes["a-keeper"], w.nodes["b-keeper"], w.nodes["c-keeper"]}
	a, b, c := on[0], on[1], on[2]
	w.play([]scenario{
		{"one with a DatabaseCopy holds up new copies", func(t *testing.T, w *world) {
			w.api.put("databasecopies", aReportOf("off-keeper"))
			for _, m := range on {
				m.start().use()
			}
			for _, m := range on {
				m.hasCondition(sqlite.CaughtUp, "False", "off-keeper")
				equal(t, m.saved().Whole, false)
			}
		}},
		{"deleting its DatabaseCopy lets them go on", func(t *testing.T, w *world) {
			w.api.remove("databasecopies", aReportOf("off-keeper").Name)
			for _, m := range on {
				m.becomesWhole()
			}
		}},
		{"one that never had the Database holds up nothing", func(t *testing.T, w *world) {
			for _, m := range on {
				m.wipe()
			}
			for _, m := range on {
				m.start().use()
			}
			for _, m := range on {
				m.becomesWhole()
			}
		}},
		{"a copy without a DatabaseCopy confirms nothing", func(t *testing.T, w *world) {
			c.stop()
			w.api.refuseReports(true)
			w.api.remove("databasecopies", aReportOf(b.name).Name)
			eventually(t, "b knows that its DatabaseCopy is gone", func() bool { return !b.saved().Registered })
			waits := a.notify()
			waits.wait(a.set("unconfirmed", 1))
			waits.staysOpen("b has no DatabaseCopy, and c is off")
			equal(t, b.position("unconfirmed"), -1)
			b.set("local", 2) // The programs of b go on.
			w.api.refuseReports(false)
			waits.isDurable()
			equal(t, w.api.copies(t)[b.name].Spec.Node, b.name)
			a.sees("local", 2)
			c.start()
		}},
		{"a new copy confirms nothing before its DatabaseCopy", func(t *testing.T, w *world) {
			c.wipe()
			w.api.remove("databasecopies", aReportOf(c.name).Name)
			b.stop()
			w.api.refuseReports(true)
			check(t, os.Remove(state(c.path("state")).savedFile(mustUID(databaseUID))))
			c.start().use()
			waits := a.notify()
			waits.wait(a.set("new", 3))
			waits.staysOpen("c has no DatabaseCopy, and b is off")
			c.set("on-c", 4)
			w.api.refuseReports(false)
			waits.isDurable()
			a.sees("on-c", 4)
			b.start()
		}},
	})
}

// TestTheOverlapHasTheEdit tries every small cluster. An edit is durable when
// C registered durable copies confirmed it. A copy that is not whole can have
// lost what it confirmed. When has says yes, the copies that were compared
// have the edit, if any durable copy still does.
func TestTheOverlapHasTheEdit(t *testing.T) {
	const (
		absent     = iota // no DatabaseCopy, and silent
		whole             // linked, compared, and whole
		emptied           // linked, compared, and not whole
		waiting           // linked and whole, but not compared yet
		knownAway         // among the peers, and not linked
		registered        // away, with a DatabaseCopy, and not among the peers
		states
	)
	asked := time.Now()
	yes, no := 0, 0
	try := func(copies int, peers []int, confirmed int, selfWhole bool, census time.Time) {
		w := &wants{facts: facts{Copies: copies, Durable: true, Whole: selfWhole, Registered: true, Peers: map[string]bool{}}, census: census}
		c := newCatching(&live{wants: w})
		found, left := confirmed&1 != 0 && selfWhole, confirmed&1 != 0 && selfWhole
		for i, state := range peers {
			name, has := fmt.Sprint("n", i), confirmed>>(i+1)&1 != 0
			if has && state == absent {
				return // An agent without a DatabaseCopy confirms nothing.
			}
			left = left || has && state != emptied
			switch state {
			case absent:
				w.silent = append(w.silent, name)
			case registered:
				w.silent, w.holders = append(w.silent, name), append(w.holders, name)
			case whole, emptied, waiting, knownAway:
				w.facts.Peers[name] = true
				if state == whole || state == emptied {
					c.done[name] = 11
				}
				if state == whole {
					c.whole[name] = 5
					found = found || has
				}
			}
		}
		if ok, _ := c.has(&request{at: 10, since: asked}); !ok {
			no++
		} else if yes++; left && !found {
			t.Fatalf("copies %d, peers %v, confirmed by %b, self whole %v: the answer is yes and the edit is missing", copies, peers, confirmed, selfWhole)
		}
	}
	most := 3
	if *soak > 0 {
		most = 4 // It is six times the work.
	}
	for n := range most + 1 {
		clusters := 1
		for range n {
			clusters *= states
		}
		for id := range clusters {
			peers := make([]int, n)
			for i, rest := 0, id; i < n; i, rest = i+1, rest/states {
				peers[i] = rest % states
			}
			for confirmed := range 1 << (n + 1) {
				for _, selfWhole := range []bool{true, false} {
					for _, census := range []time.Time{{}, asked.Add(1)} {
						if copies := bits.OnesCount(uint(confirmed)); copies > 0 {
							try(copies, peers, confirmed, selfWhole, census)
						}
					}
				}
			}
		}
	}
	if yes == 0 || no == 0 {
		t.Fatalf("the model gave %d times yes and %d times no", yes, no)
	}
}

// TestANodeThatIsGoneMakesNoReport keeps the agent and the operator from
// making and deleting one object forever.
func TestANodeThatIsGoneMakesNoReport(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	eventually(t, "a has its DatabaseCopy", func() bool { return a.saved().Registered })
	w.api.remove("nodes", a.name)
	eventually(t, "a knows that its Node is gone", func() bool {
		agent := a.agent.Load()
		agent.mu.Lock()
		defer agent.mu.Unlock()
		_, exists := informer.Cached[core.Node](agent.cluster.nodes, a.name)
		return !exists
	})
	w.api.remove("databasecopies", aReportOf(a.name).Name)
	eventually(t, "a knows that its DatabaseCopy is gone", func() bool { return !a.saved().Registered })
	equal(t, len(w.api.copies(t)), 0)
	w.api.put("nodes", aNode(a.name, true))
	eventually(t, "a has a DatabaseCopy again", func() bool { return a.saved().Registered })
}
