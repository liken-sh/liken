package main

import (
	"errors"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

// node-2 has booted as a follower, but its old Node still needs
// deleting. A previous cluster-operator recorded a turn for node-1
// before it learned about the demotion.
func departureFleet(t *testing.T, phase api.Phase, grantedAgo time.Duration, turns ...cluster.RebootTurn) *fakeapi.Server {
	t.Helper()
	machines, _ := rolloutInputs(
		rolloutEntry{"node-1", phase, fresh, true, grantedAgo},
		rolloutEntry{"node-2", api.PhaseUpdatePending, fresh, true, grantedAgo})
	machines[0].Status.Role = api.RoleLeader
	machines[1].Status.Role = api.RoleFollower
	machines[1].Status.Conditions = api.SetCondition(machines[1].Status.Conditions, api.Condition{
		Type: "NodeCurrent", Status: api.ConditionFalse, Reason: "AwaitingTurn",
	}, passTime)
	var nodes, requests []map[string]any
	for _, m := range machines {
		m.APIVersion, m.Kind = api.APIVersion, "Machine"
		m.Metadata.ResourceVersion, m.Metadata.UID = "5", "uid-"+m.Metadata.Name
		nodes = append(nodes, asObject(t, m))
		requests = append(requests, requestObject(t, approvedRequest(m.Metadata.Name)))
	}
	c := withTurns(2, turns...)
	c.APIVersion, c.Kind = api.APIVersion, "Cluster"
	c.Metadata = api.ObjectMeta{Name: "lab", ResourceVersion: "5", UID: "uid-lab"}
	c.Spec.Leaders = []string{"node-1"}
	budget := disruption.NewDefaultBudget(2)
	budget.Metadata.ResourceVersion = "5"
	return raceFleetWith(t, map[string]*fakeapi.Collection{
		kubernetes.MachinesPath:    {APIVersion: api.APIVersion, Kind: "Machine", Items: nodes},
		kubernetes.ClustersPath:    {APIVersion: api.APIVersion, Kind: "Cluster", Items: []map[string]any{asObject(t, c)}},
		kubernetes.BudgetsPath:     {APIVersion: api.APIVersion, Kind: "MachineDisruptionBudget", Items: []map[string]any{asObject(t, budget)}},
		kubernetes.DisruptionsPath: {APIVersion: api.APIVersion, Kind: "Disruption", Items: requests},
	})
}

func TestALateGrantCannotBlockDemotionCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := departureFleet(t, api.PhaseUpdatePending, -1, turnAt("node-1", "5"))
		r := leadingReader(t, fake)
		recording, posted := recordingReader(t, fake)
		r.recorder = recording.recorder
		old, err := kubernetes.GetMachine(r.client, "node-1")
		if err != nil {
			t.Fatal(err)
		}

		reconcileAt(t, r)

		if got := storedTurns(t, r.client); !slices.Equal(got, []string{"node-1"}) {
			t.Errorf("turns after deferral = %v, want node-1 until a fresh read", got)
		}
		old.Status.Conditions = api.SetCondition(old.Status.Conditions, api.Condition{
			Type: machine.RebootApprovedCondition, Status: api.ConditionTrue, Reason: "DisruptionBudgetAllows",
		}, passTime)
		if _, err := kubernetes.PublishStatus(r.client, old, &old.Status); !errors.Is(err, apiclient.ErrConflict) {
			t.Fatalf("late grant returned %v, want a conflict", err)
		}
		want := []string{"Normal RebootTurnReclaimed: Deferred the turn at Machine resourceVersion 5 to keep one leader out of service at a time"}
		if got := postedAbout(posted, machineKind, "node-1"); !slices.Equal(got, want) {
			t.Errorf("Events about node-1 = %q", got)
		}

		reconcileAt(t, r)

		if got := grantHolders(t, r.client); !slices.Equal(got, []string{"node-2"}) {
			t.Errorf("grants = %v, want only the cleanup turn", got)
		}
	})
}

func TestConflictingLeaderTurnsAfterHandoff(t *testing.T) {
	for _, tc := range []struct {
		name          string
		phase         api.Phase
		version       string
		grantAge      time.Duration
		first, second []string
	}{
		{"both grants pending", api.PhaseUpdatePending, "5", -1, nil, []string{"node-2"}},
		{"neither grant claimed", api.PhaseUpdatePending, "4", fresh, nil, []string{"node-2"}},
		{"first grant claimed", api.PhaseUpdating, "4", fresh, []string{"node-1"}, []string{"node-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := departureFleet(t, tc.phase, tc.grantAge, turnAt("node-1", tc.version), turnAt("node-2", tc.version))
			r := leadingReader(t, fake)

			reconcileAt(t, r)
			if got := grantHolders(t, r.client); !slices.Equal(got, tc.first) {
				t.Errorf("first pass grants = %v, want %v", got, tc.first)
			}
			reconcileAt(t, r)
			if got := grantHolders(t, r.client); !slices.Equal(got, tc.second) {
				t.Errorf("second pass grants = %v, want %v", got, tc.second)
			}
		})
	}
}

func TestALateReclaimCannotEndAClaimedTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := departureFleet(t, api.PhaseUpdatePending, fresh, turnAt("node-1", "4"), turnAt("node-2", "4"))
		slow := newRequestBlocker(fake, http.MethodPut, machinePath("node-1")+"/status", true)
		r := leadingReader(t, slow)
		m, err := kubernetes.GetMachine(r.client, "node-1")
		if err != nil {
			t.Fatal(err)
		}

		reconcileAt(t, r)
		m.Status.Phase = api.PhaseUpdating
		if _, err := kubernetes.PublishStatus(r.client, m, &m.Status); err != nil {
			t.Fatal(err)
		}
		slow.release()
		reconcileAt(t, r)

		if got := grantHolders(t, r.client); !slices.Equal(got, []string{"node-1"}) {
			t.Errorf("grants after the claim = %v, want only node-1", got)
		}
	})
}

func TestADeferredLeaderGetsATurnOnceCleanupFinishes(t *testing.T) {
	fake := departureFleet(t, api.PhaseUpdatePending, -1, turnAt("node-1", "5"))
	r := leadingReader(t, fake)
	reconcileAt(t, r)
	reconcileAt(t, r)
	finishTurn(t, r.client, "node-2")
	m, err := kubernetes.GetMachine(r.client, "node-2")
	if err != nil {
		t.Fatal(err)
	}
	m.Status.Conditions = api.SetCondition(m.Status.Conditions, api.Condition{
		Type: "NodeCurrent", Status: api.ConditionTrue, Reason: "NodeMatchesRole",
	}, passTime)
	if _, err := kubernetes.PublishStatus(r.client, m, &m.Status); err != nil {
		t.Fatal(err)
	}

	reconcileAt(t, r)
	reconcileAt(t, r)

	if got := grantHolders(t, r.client); !slices.Equal(got, []string{"node-1"}) {
		t.Errorf("grants after cleanup = %v, want node-1", got)
	}
	leader, err := kubernetes.GetMachine(r.client, "node-1")
	if err != nil {
		t.Fatal(err)
	}
	if c := api.FindCondition(leader.Status.Conditions, "RebootTurnDeferred"); c != nil {
		t.Errorf("granted a turn but still reports %+v", c)
	}
}

func TestAGrantWithoutAnEntryCannotBlockCleanup(t *testing.T) {
	fake := departureFleet(t, api.PhaseUpdatePending, fresh)
	r := leadingReader(t, fake)

	reconcileAt(t, r)
	reconcileAt(t, r)

	if got := storedTurns(t, r.client); !slices.Equal(got, []string{"node-2"}) {
		t.Errorf("turns = %v, want only the cleanup turn", got)
	}
	if got := grantHolders(t, r.client); !slices.Equal(got, []string{"node-2"}) {
		t.Errorf("grants = %v, want only the cleanup grant", got)
	}
}
