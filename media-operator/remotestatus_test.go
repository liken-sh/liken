package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// A Keymap edit reaches the API server after the operator's watch read.
func editedRemote() (*fakeCluster, *Remote) {
	cluster := newFakeCluster()
	stale := houseRemote("old")
	stale.Metadata.ResourceVersion = "1"
	current := houseRemote("new")
	current.Metadata.ResourceVersion = "2"
	cluster.remotes["sofa"] = current
	return cluster, stale
}

func TestRemoteStatusRetryPreservesAConcurrentKeymapEdit(t *testing.T) {
	cluster, stale := editedRemote()
	client := testAPIClient(t, cluster.handler(t))
	_, wrote, err := writeRemoteStatus(client, stale, RemoteStatus{Player: "theater"})
	mustSucceed(t, err)
	mustMatch(t, wrote, true)
	stored := cluster.remotes["sofa"]
	mustMatch(t, stored.Status.Player, "theater")
	mustMatch(t, stored.Spec.Keymap, "new")
}

func TestRemoteStatusRetrySkipsAnAlreadyStoredTransition(t *testing.T) {
	cluster, stale := editedRemote()
	desired := RemoteStatus{Conditions: []conditions.Condition{{Type: busReadyCondition, Status: conditions.True}}}
	cluster.remotes["sofa"].Status = desired
	client := testAPIClient(t, cluster.handler(t))
	held, wrote, err := writeRemoteStatus(client, stale, desired)
	mustSucceed(t, err)
	mustMatch(t, wrote, false)
	mustMatchAll(t, held, desired.Conditions)
	mustMatch(t, countMethod(cluster.requests, http.MethodPut), 1)
}

func TestRemoteStatusRetryCannotOverwriteAnUnreadableRemote(t *testing.T) {
	cluster, stale := editedRemote()
	cluster.fails[remotePath("house", "sofa")] = true
	client := testAPIClient(t, cluster.handler(t))
	_, wrote, err := writeRemoteStatus(client, stale, RemoteStatus{Player: "theater"})
	mustFail(t, err)
	mustMatch(t, wrote, false)
	mustMatch(t, cluster.remotes["sofa"].Status.Player, "")
}

func TestInvalidConditionTimeDoesNotOverwriteTheRemote(t *testing.T) {
	invalid := RemoteStatus{Conditions: []conditions.Condition{{Type: busReadyCondition, LastTransitionTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}}}
	for _, tc := range []struct {
		name          string
		held, desired RemoteStatus
	}{
		{"held", invalid, RemoteStatus{}}, {"desired", RemoteStatus{}, invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster()
			remote := houseRemote("")
			remote.Status = tc.held
			client := testAPIClient(t, cluster.handler(t))
			_, wrote, err := writeRemoteStatus(client, remote, tc.desired)
			mustFail(t, err)
			mustMatch(t, wrote, false)
			mustMatch(t, len(cluster.requests), 0)
		})
	}
}

func TestBadRetainedMessagesLeaveTheLastCapabilitiesAndAllowCycling(t *testing.T) {
	media := testOperator(t, newFakeCluster(), make(chan struct{}, 1))
	codes := remoteCodesTopic(defaultTopicBase, "house", "sofa")
	media.handleBusMessage(codes, []byte(`{"keys":[304]}`))
	media.handleBusMessage(codes, []byte(`{"keys":`))
	media.handleBusMessage(remoteAvailabilityTopic(defaultTopicBase, "house", "sofa"), nil)
	media.handleBusMessage(playStatusTopic(defaultTopicBase, "house", "movie"), []byte(`{`))
	media.handleBusMessage(remoteFocusTopic(defaultTopicBase, "house", "sofa")+"/cycle", []byte("1"))
	held, ok := media.codes.codesFor("house/sofa")
	mustMatch(t, ok, true)
	mustMatchAll(t, held.Keys, []uint16{304})
	mustMatchAll(t, media.focus.takeCycles(), []string{"house/sofa"})
	mustMatch(t, media.reports.latestFor("house", "movie"), nil)
}
