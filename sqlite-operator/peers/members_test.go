package peers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/informer"
)

func sliceEvent(kind, name, family, version string, members ...Member) string {
	endpoints := []any{}
	for _, m := range members {
		endpoints = append(endpoints, map[string]any{"addresses": m.Addresses, "nodeName": m.Node, "conditions": map[string]bool{"ready": false}, "targetRef": map[string]string{"kind": "Pod", "uid": m.PodUID}})
	}
	event, _ := json.Marshal(map[string]any{"type": kind, "object": map[string]any{
		"kind": "EndpointSlice", "apiVersion": "discovery.k8s.io/v1", "addressType": family,
		"metadata":  map[string]any{"name": name, "namespace": "test", "resourceVersion": version},
		"endpoints": endpoints,
	}})
	return string(event)
}

const bookmark = `{"type":"BOOKMARK","object":{"apiVersion":"discovery.k8s.io/v1","kind":"EndpointSlice","metadata":{"resourceVersion":"2","annotations":{"k8s.io/initial-events-end":"true"}}}}`

func (a *agent) watch(t testing.TB, initial []Member) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/discovery.k8s.io/v1/namespaces/test/endpointslices" || r.URL.Query().Get("labelSelector") != "kubernetes.io/service-name=sqlite-operator-peers" || r.URL.Query().Get("watch") != "true" {
			t.Errorf("unexpected request %v", r.URL)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("sendInitialEvents") == "true" {
			fmt.Fprintln(w, sliceEvent("ADDED", "v4", "IPv4", "1", initial...))
			fmt.Fprintln(w, bookmark)
		}
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case event := <-a.changes:
				fmt.Fprintln(w, event)
				w.(http.Flusher).Flush()
			}
		}
	}
}

func TestMembersReportsOnlyChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		var counts []int
		a.cfg.Members = func() { counts = append(counts, len(a.Members())) }
		a.start(t)
		synctest.Wait()
		before := slices.Clone(counts)
		equal(t, before[len(before)-1], 2)
		a.changes <- strings.ReplaceAll(sliceEvent("MODIFIED", "v4", "IPv4", "3", w.members...), `"ready":false`, `"ready":true`)
		synctest.Wait()
		equal(t, counts, before)
	})
}

// TestReadyAfterTheFirstList stays ready through an outage, because the links
// go on with the list that it has.
func TestReadyAfterTheFirstList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		equal(t, a.Ready(), false)
		a.api.SetDown(true)
		a.start(t)
		equal(t, a.Ready(), false)
		equal(t, a.Known(), false) // Nothing is saved either.
		a.api.SetDown(false)
		time.Sleep(time.Minute) // the last backoff of the reflector
		synctest.Wait()
		equal(t, a.Ready(), true)
		a.api.SetDown(true)
		synctest.Wait()
		equal(t, a.Ready(), true)
	})
}

func TestOfflineStartAndRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 3)
		first := w.agent(0)
		first.start(t)
		first.stop()
		a := w.agent(0)
		a.cfg.StateDir = first.cfg.StateDir
		a.api.SetDown(true)
		a.start(t)
		equal(t, a.Members(), w.members)
		a.api.SetDown(false)
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "3", w.members[1])
		// A new address proves that the watch resumed. Without our own
		// endpoint the list cannot establish who has left.
		a.changes <- sliceEvent("ADDED", "v6", "IPv6", "4", Member{"n1", []string{"2001:db8::2"}, "uid-1"})
		receive(t, a.attempt6)
		synctest.Wait()
		equal(t, len(a.Members()), 3)
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "5", w.members[:2]...)
		synctest.Wait()
		equal(t, len(a.Members()), 2)
		equal(t, a.Members()[1].Addresses, []string{"192.0.2.2", "2001:db8::2"})
	})
}

func TestAddressChangeAndLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.pair()
		changed := Member{"n1", []string{"192.0.2.3"}, "uid-1"}
		w.net.route("192.0.2.3:8443", b.listener)
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "3", w.members[0], changed)
		synctest.Wait()
		equal(t, len(b.events), 1)
		equal(t, receive(t, b.events), "n0 hello n0")
		equal(t, receive(t, a.events), "n1 lost")
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "4", w.members[0])
		synctest.Wait()
		equal(t, a.Members(), w.members[:1])
		equal(t, a.Send("n1", Message{}), false)
		equal(t, b.up("n0"), false)
		equal(t, a.up("n1"), false)
	})
}

func TestRemovalReportsOneGapBeforeRejoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, _ := w.pair()
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "3", w.members[0])
		synctest.Wait()
		equal(t, len(a.events), 1)
		equal(t, receive(t, a.events), "n1 lost")
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "4", w.members...)
		equal(t, receive(t, a.events), "n1 hello n1")
	})
}

func TestEmptySliceDuringOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.pair()
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "3")
		synctest.Wait()
		a.api.SetDown(true)
		synctest.Wait()
		equal(t, a.Members(), w.members)
		equal(t, a.Send("n1", Message{Body: []byte("still here")}), true)
		equal(t, receive(t, b.events), "n0 still here")
	})
}

// A connection can die after streaming the slice containing this node
// but before the bookmark that establishes the complete collection.
func TestInterruptedListKeepsOfflineLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		first := w.agent(0)
		first.start(t)
		first.stop()
		a, b := w.agent(0), w.agent(1)
		a.cfg.StateDir = first.cfg.StateDir
		partial := apiservertest.Start(t, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Content-Type", "application/json")
			fmt.Fprintln(rw, sliceEvent("ADDED", "v4", "IPv4", "1", w.members[0]))
			rw.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		client, err := informer.ForConfig(partial.Config())
		check(t, err)
		a.cfg.Client = client
		a.start(t)
		partial.SetDown(true)
		b.start(t)
		equal(t, receive(t, b.events), "n0 hello n0")
		equal(t, receive(t, a.events), "n1 hello n1")
		equal(t, a.Members(), w.members)
	})
}

func TestABadEndpointStopsNoOtherChange(t *testing.T) {
	good := func(node, uid string, conditions map[string]bool) map[string]any {
		return map[string]any{"addresses": []string{"192.0.2.7"}, "nodeName": node, "conditions": conditions, "targetRef": map[string]string{"kind": "Pod", "uid": uid}}
	}
	ready := map[string]bool{"ready": true}
	leaving := map[string]bool{"ready": true, "terminating": true}
	for _, test := range []struct {
		name      string
		endpoints []map[string]any
		want      string // the pod of n1
		refused   int
	}{
		{"no pod", []map[string]any{{"addresses": []string{"192.0.2.9"}, "nodeName": "n1"}}, "uid-1", 1},
		{"wrong family", []map[string]any{{"addresses": []string{"2001:db8::9"}, "nodeName": "n1", "targetRef": map[string]string{"kind": "Pod", "uid": "x"}}}, "uid-1", 1},
		{"the old pod terminates", []map[string]any{good("n1", "a-new", map[string]bool{}), good("n1", "uid-1", leaving)}, "a-new", 0},
		{"one of two is ready", []map[string]any{good("n1", "uid-1", map[string]bool{"ready": false}), good("n1", "a-new", ready)}, "a-new", 0},
		{"two alike", []map[string]any{good("n1", "z-new", ready), good("n1", "uid-1", ready)}, "uid-1", 0},
		{"two new ones", []map[string]any{good("n1", "z-new", ready), good("n1", "a-new", ready)}, "z-new", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				a.start(t)
				endpoints := append([]map[string]any{good("n0", "uid-0", ready), good("n2", "uid-2", ready)}, test.endpoints...)
				event, err := json.Marshal(map[string]any{"type": "MODIFIED", "object": map[string]any{
					"kind": "EndpointSlice", "apiVersion": "discovery.k8s.io/v1", "addressType": "IPv4",
					"metadata": map[string]any{"name": "v4", "namespace": "test", "resourceVersion": "3"}, "endpoints": endpoints,
				}})
				check(t, err)
				a.changes <- string(event)
				synctest.Wait()
				members := a.Members()
				equal(t, len(members), 3)
				equal(t, members[1].PodUID, test.want)
				equal(t, len(a.refused), test.refused)
			})
		})
	}
}

// TestAListIsKnownWithItsMembers stops the mesh where it is about to store the
// saved list. It runs on the real clock, because a wait for a mutex stops the
// clock of a bubble.
func TestAListIsKnownWithItsMembers(t *testing.T) {
	w := newWorld(t, 2)
	a := w.agent(0)
	check(t, saveMembers(a.cfg.StateDir, w.members))
	a.api.SetDown(true)
	a.Mesh.mu.RLock()
	a.run(t)
	for range 100 {
		if a.known && len(a.members) == 0 {
			a.Mesh.mu.RUnlock()
			t.Fatal("the list counts as known, and its members are not there")
		}
		time.Sleep(time.Millisecond)
	}
	a.Mesh.mu.RUnlock()
	for range 1000 {
		if a.Known() {
			break
		}
		time.Sleep(time.Millisecond)
	}
	equal(t, a.Known(), true)
	equal(t, len(a.Members()), 2)
}

// TestAListWithoutThisNode can be one that is still being made, so it does not
// say who is there.
func TestAListWithoutThisNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.cfg.Node = "n9"
		a.start(t)
		equal(t, a.Ready(), true)
		equal(t, len(a.Members()), 2)
		equal(t, a.Known(), false)
	})
}

// TestTheServiceIsDeleted takes the EndpointSlice away. That does not say that
// any node left.
func TestTheServiceIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.pair()
		a.changes <- sliceEvent("DELETED", "v4", "IPv4", "3", w.members...)
		synctest.Wait()
		equal(t, a.Members(), w.members)
		equal(t, a.Send("n1", Message{Body: []byte("after")}), true)
		equal(t, receive(t, b.events), "n0 after")
	})
}
