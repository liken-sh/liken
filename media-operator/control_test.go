package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func onlySinkPatch(t *testing.T, cluster *fakeCluster) sinkPatch {
	t.Helper()
	if len(cluster.sinkCommands) != 1 {
		t.Fatalf("got %d sink requests, want 1", len(cluster.sinkCommands))
	}
	return cluster.sinkCommands[0]
}

func onlySinkLevel(t *testing.T, cluster *fakeCluster) float64 {
	t.Helper()
	body := onlySinkPatch(t, cluster).body
	level, found, err := unstructured.NestedFloat64(body, "status", "commands", "volume", "level")
	mustSucceed(t, err)
	if !found {
		t.Fatalf("missing status.commands.volume.level in %v", body)
	}
	return level
}

func TestLocalVolumeWithOrWithoutAnExplicitControl(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choice *ControlChoice
	}{
		{"omitted", nil},
		{"explicit", &ControlChoice{Mode: "Local"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := volumeCluster()
				player := cluster.players["theater"]
				player.Metadata.Generation = 3
				player.Spec.Control = tc.choice
				player.Status.Control = &ControlStatus{Mode: "Legacy", ObservedGeneration: 2}
				media := testOperator(t, cluster, make(chan struct{}, 1))
				media.pass()
				mustMatch(t, *cluster.players["theater"].Status.Control, ControlStatus{Mode: "Local", ObservedGeneration: 3})
				media.commandVolume("house", "theater", []byte(`{"step":"up"}`))
				synctest.Wait()
				mustMatch(t, onlySinkLevel(t, cluster), 45)
			})
		})
	}
}

func TestUnboundControlDoesNotPreserveAnObsoleteMode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		r.control.Spec.PlayerRef.Name = "other"
		r.player().Status.Control = &ControlStatus{Mode: "Legacy", ObservedGeneration: 2}
		r.pass()
		mustMatch(t, r.player().Status.Control, nil)
	})
}

func (f *fakeCluster) serveControl(t *testing.T, w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeObject(w, f.controls[path.Base(r.URL.Path)])
		return
	}
	mustMatch(t, r.Method, http.MethodPatch)
	mustMatch(t, r.URL.Query().Get("fieldManager"), applyFieldManager)
	var incoming PlayerControl
	mustSucceed(t, json.NewDecoder(r.Body).Decode(&incoming))
	mustMatch(t, incoming.Status.Provider, nil)
	c := f.controls[incoming.Metadata.Name]
	if c == nil {
		w.WriteHeader(404)
		return
	}
	if c.Metadata.ResourceVersion != incoming.Metadata.ResourceVersion || c.Metadata.UID != incoming.Metadata.UID {
		w.WriteHeader(409)
		return
	}
	c.Status.Player = incoming.Status.Player
	version, _ := strconv.Atoi(c.Metadata.ResourceVersion)
	c.Metadata.ResourceVersion = strconv.Itoa(version + 1)
	writeObject(w, c)
}

type controlledRoom struct {
	cluster  *fakeCluster
	control  *PlayerControl
	media    *operator
	messages map[string][]brokerPublish
	lease    *servedCollection
	server   *collectionServer
}

func (r *controlledRoom) player() *Player { return r.cluster.players["theater"] }
func (r *controlledRoom) pass(plays ...Play) {
	runPlayers(r.media, []Player{*r.player()}, plays)
	synctest.Wait()
}

var roomLeader = ProviderLeaseRef{Namespace: "system", Name: "provider", HolderIdentity: "leader-a"}

func roomLease(holder string) *providerLease {
	lease := &providerLease{Metadata: ObjectMeta{Name: roomLeader.Name, Namespace: roomLeader.Namespace, UID: "lease"}}
	lease.Spec.HolderIdentity = holder
	lease.Spec.RenewTime = time.Now().UTC().Format(time.RFC3339Nano)
	lease.Spec.LeaseDurationSeconds = 10
	return lease
}

func addRoomControl(cluster *fakeCluster) *PlayerControl {
	cluster.players["theater"].Spec.Control = &ControlChoice{Mode: controlExternal, Name: "room"}
	control := &PlayerControl{Metadata: ObjectMeta{Name: "room", Namespace: "house", UID: "control", ResourceVersion: "1"}}
	control.Spec.PlayerRef.Name = "theater"
	cluster.controls["room"] = control
	return control
}

func newControlRoom(t *testing.T) *controlledRoom {
	t.Helper()
	r := &controlledRoom{cluster: volumeCluster(), server: newCollectionServer()}
	p := r.player()
	p.Metadata.Generation = 3
	p.Metadata.UID = "player"
	r.control = addRoomControl(r.cluster)
	media, broker := caughtUpOperator(t, r.cluster)
	r.media = media
	r.messages = map[string][]brokerPublish{}
	go func() {
		for {
			select {
			case pub := <-broker.pubs:
				r.messages[pub.topic] = append(r.messages[pub.topic], pub)
			case <-t.Context().Done():
				return
			}
		}
	}()
	r.media.focus.setMark(controllerKey("house", "sofa"), "theater")
	r.lease = r.server.serve(t, leaseResource, "Lease", roomLease(roomLeader.HolderIdentity))
	r.server.collections[groupPath(leaseResource)+"/namespaces/system/leases"] = r.lease
	ctx, stop := context.WithCancel(t.Context())
	r.media.view.leases = providerLeases{ctx: ctx, client: testWatcher(t, r.server.handler()), wake: r.media.wake}
	t.Cleanup(func() { stop(); synctest.Wait() })
	r.pass()
	return r
}
func (r *controlledRoom) connect() {
	r.control.Status.Provider = &ProviderReport{Session: r.control.Status.Player.Session, LeaseRef: roomLeader, Volume: &ProviderVolume{
		Reachable: true, Level: -30, Min: -60, Max: 0, Step: 0.5, Indicator: "External",
	}}
	r.pass()
	r.pass()
}
func TestControlPublishesSessionAndReceivesTheProvidersScale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newControlRoom(t)
		mustMatch(t, *r.player().Status.Control, ControlStatus{Mode: "External", Name: "room", ObservedGeneration: 3})
		report := r.control.Status.Player
		mustMatch(t, report.Session != "", true)
		mustMatch(t, report.UID, "player")
		mustMatch(t, report.Generation, int64(3))
		mustMatch(t, report.Awake, true)
		mustMatch(t, *report.Screen, ControlScreen{Node: testNode, Monitor: testMonitor, IdleClaim: "house/" + idleClaimName("theater")})
		mustMatchAll(t, report.Sinks, houseSinks())
		mustMatch(t, strings.Contains(string(r.messages[theaterVolumeTopic()][0].payload), `"available":false`), true)
		r.connect()
		mustMatch(t, string(r.messages[theaterVolumeTopic()][1].payload), `{"level":0.5,"muted":false,"indicator":"receiver"}`)
		press(r.media, "KEY_VOLUMEUP", 1)
		synctest.Wait()
		r.pass()
		next := r.control.Status.Player
		mustMatch(t, next.VolumeAsk.Level, -29.5)
		mustMatch(t, next.InputAsk.Action, inputEnsure)
		mustMatch(t, len(r.cluster.sinkCommands), 0)
	})
}
