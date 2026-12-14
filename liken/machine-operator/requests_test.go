package main

// The machine's Disruptions: the request this operator keeps for its
// staged documents, and a person's request to reboot the running boot.

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

var (
	stagedSpec = machine.PendingDisruption{Condition: "SpecConverged", Kind: machine.DisruptionReboot,
		Hash: "9d3b2a7c11e4", Summary: "the machine spec: modules"}
	stagedCluster = machine.PendingDisruption{Condition: "ClusterConverged", Kind: machine.DisruptionRestart,
		Hash: "51f0e2d8aa90", Summary: "the cluster document: k3s flags"}
	personsReboot = machine.PendingDisruption{Condition: rebootRequestCondition, Kind: machine.DisruptionReboot,
		Hash: "0c1e9a2b77b0", Summary: "a reboot of this machine, with no change to apply"}
	noDemotion = api.Condition{Type: "NodeCurrent", Status: api.ConditionTrue, Reason: "NodeMatchesRole"}
)

// The operator's own request covers every staged document and a
// demotion. Its kind is a reboot when any of them needs one, and a
// person's reboot is left to the person's own request.
func TestTheOwnRequestCoversWhatWaits(t *testing.T) {
	cases := []struct {
		name     string
		pending  []machine.PendingDisruption
		demotion api.Condition
		kind     disruption.Kind
		reason   string
	}{
		{"a restart alone", []machine.PendingDisruption{stagedCluster}, noDemotion,
			disruption.KindRestart, "the cluster document: k3s flags (51f0e2d8aa90)"},
		{"a reboot covers the restart", []machine.PendingDisruption{stagedSpec, stagedCluster}, noDemotion,
			disruption.KindReboot, "the machine spec: modules (9d3b2a7c11e4); the cluster document: k3s flags (51f0e2d8aa90)"},
		{"a person's reboot is left out", []machine.PendingDisruption{stagedCluster, personsReboot}, noDemotion,
			disruption.KindRestart, "the cluster document: k3s flags (51f0e2d8aa90)"},
		{"a demotion", nil, api.Condition{Type: "NodeCurrent", Reason: "AwaitingTurn"},
			disruption.KindReboot, "the demotion of this machine to follower"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spec := ownRequest("node-4", c.pending, c.demotion)

			if spec == nil || spec.Kind != c.kind || spec.Reason != c.reason || spec.Requester != disruption.MachineOperator {
				t.Errorf("own request = %+v, want a %s for %q", spec, c.kind, c.reason)
			}
		})
	}
}

func TestNothingWaitingMeansNoOwnRequest(t *testing.T) {
	if spec := ownRequest("node-4", []machine.PendingDisruption{personsReboot}, noDemotion); spec != nil {
		t.Errorf("own request = %+v, want none", spec)
	}
}

// The request's hash depends on what it covers, so a change to any
// staged document changes it.
func TestTheOwnRequestsHashFollowsTheStagedDocuments(t *testing.T) {
	before := ownRequest("node-4", []machine.PendingDisruption{stagedSpec, stagedCluster}, noDemotion)
	reordered := ownRequest("node-4", []machine.PendingDisruption{stagedCluster, stagedSpec}, noDemotion)
	edited := stagedSpec
	edited.Hash = "77aa0b1c2d3e"
	after := ownRequest("node-4", []machine.PendingDisruption{edited, stagedCluster}, noDemotion)

	if before.Hash != reordered.Hash || before.Hash == after.Hash {
		t.Errorf("hashes %.12s, %.12s, %.12s; want the first two equal and the third different",
			before.Hash, reordered.Hash, after.Hash)
	}
}

// requestsAPI serves the Disruptions collection.
func requestsAPI(items ...disruption.Disruption) *fakeapi.Server {
	var objects []map[string]any
	for _, d := range items {
		raw, _ := json.Marshal(d)
		var object map[string]any
		_ = json.Unmarshal(raw, &object)
		objects = append(objects, object)
	}
	return fakeapi.New(map[string]*fakeapi.Collection{
		"/apis/liken.sh/v1alpha1/disruptions": {APIVersion: api.APIVersion, Kind: "Disruption", Items: objects},
	})
}

func storedRequests(t *testing.T, c *apiclient.Client) []disruption.Disruption {
	t.Helper()
	r := &reader{client: c}
	held, err := r.requests("node-4")
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func requestingNode4() *machine.Machine {
	return &machine.Machine{Metadata: api.ObjectMeta{Name: "node-4", UID: "uid-node-4"}}
}

// The operator creates its request, updates it when more is staged,
// keeps an approval through the update, and deletes it when nothing
// waits.
func TestTheOwnRequestFollowsWhatWaits(t *testing.T) {
	c := testClient(t, requestsAPI())
	r := &reader{client: c}
	m := requestingNode4()

	syncOwnRequest(r, m, nil, ownRequest("node-4", []machine.PendingDisruption{stagedCluster}, noDemotion))
	created := storedRequests(t, c)
	if len(created) != 1 || created[0].Metadata.Name != "node-4.machine-operator" || created[0].Spec.Kind != disruption.KindRestart {
		t.Fatalf("after the create, the requests are %+v, want one", created)
	}
	if owner := created[0].Metadata.OwnerReferences; len(owner) != 1 || owner[0].Kind != "Machine" || owner[0].UID != "uid-node-4" {
		t.Errorf("the request's owners are %+v, want the Machine", owner)
	}

	approved := created[0]
	approved.Spec.ApprovedHash = "aaaaaaaaaaaa"
	syncOwnRequest(r, m, []disruption.Disruption{approved},
		ownRequest("node-4", []machine.PendingDisruption{stagedSpec, stagedCluster}, noDemotion))
	updated := storedRequests(t, c)
	if len(updated) != 1 || updated[0].Spec.Kind != disruption.KindReboot || updated[0].Spec.ApprovedHash != "aaaaaaaaaaaa" {
		t.Fatalf("after the update, the requests are %+v, want one Reboot that keeps approvedHash aaaaaaaaaaaa", updated)
	}

	syncOwnRequest(r, m, updated, nil)
	if left := storedRequests(t, c); len(left) != 0 {
		t.Errorf("after nothing waits, the requests are %+v, want none", left)
	}
}

func TestAClusterWithoutDisruptionsCannotConfirmTheAbsenceOfHolds(t *testing.T) {
	c := testClient(t, fakeapi.New(map[string]*fakeapi.Collection{}))

	if _, err := (&reader{client: c}).requests("node-4"); err == nil {
		t.Error("an absent Disruption API looked like a successful empty list")
	}
}

// personRequest is a person's request to reboot node-4.
func personRequest(hash, approvedHash string) disruption.Disruption {
	return *disruption.New(disruption.RebootRequestName("node-4", hash), requestingNode4(), disruption.Spec{
		Machine: "node-4", Requester: "kubernetes-admin", Kind: disruption.KindReboot, Hash: hash, ApprovedHash: approvedHash})
}

// A person's request for the running boot asks for a reboot, and on a
// Manual machine its approvedHash approves the reboot.
func TestAPersonsRequestRebootsTheMachine(t *testing.T) {
	boot := machine.BootID(machine.BootStatus{Time: &requestBootTime})
	cases := []struct {
		name    string
		policy  machine.RebootPolicy
		request disruption.Disruption
		reason  string
	}{
		{"Auto", machine.RebootAuto, personRequest(boot, ""), "RebootRequested"},
		{"Manual, unapproved", machine.RebootManual, personRequest(boot, ""), "RebootPending"},
		{"Manual, approved", machine.RebootManual, personRequest(boot, boot[:12]), "RebootRequested"},
		{"an earlier boot", machine.RebootAuto, personRequest("51f0e2d8aa90", ""), "NothingRequested"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := requestingMachine(c.policy, nil)

			conv := decideRebootRequest(m, requestFacts(requestBootTime), turnGranted, []disruption.Disruption{c.request})

			if conv.condition.Reason != c.reason {
				t.Errorf("reason = %s (%s), want %s", conv.condition.Reason, conv.condition.Message, c.reason)
			}
		})
	}
}

// A person's request for an earlier boot is marked Complete. A request
// that names no boot gets the running boot and the Machine as its
// owner.
func TestThePeoplesRequestsFollowTheBoot(t *testing.T) {
	boot := machine.BootID(machine.BootStatus{Time: &requestBootTime})
	spent := personRequest("51f0e2d8aa90aa", "")
	unnamed := personRequest("", "")
	unnamed.Metadata.Name = "node-4.reboot-now"
	unnamed.Metadata.OwnerReferences = nil
	c := testClient(t, requestsAPI(spent, unnamed))
	r := &reader{client: c}

	settlePeopleRequests(r, requestingNode4(), storedRequests(t, c), boot, requestBootTime)

	held := storedRequests(t, c)
	byName := func(name string) disruption.Disruption {
		return held[slices.IndexFunc(held, func(d disruption.Disruption) bool { return d.Metadata.Name == name })]
	}
	if d := byName(spent.Metadata.Name); !d.Complete() {
		t.Errorf("the status of the request for an earlier boot is %+v, want Complete", d.Status)
	}
	if d := byName("node-4.reboot-now"); d.Spec.Hash != boot || d.Complete() || len(d.Metadata.OwnerReferences) != 1 {
		t.Errorf("the request that named no boot = %+v, owners %+v; want the running boot, the Machine as owner, and not Complete",
			d.Spec, d.Metadata.OwnerReferences)
	}
}

func TestApprovalNamesTheWholeProposal(t *testing.T) {
	waiting := []machine.PendingDisruption{stagedCluster, stagedSpec}
	covering := ownRequest("node-4", waiting, noDemotion)
	d := disruption.New("node-4.machine-operator", requestingNode4(), *covering)
	d.Spec.ApprovedHash = covering.Hash
	for _, tc := range []struct {
		name     string
		pending  []machine.PendingDisruption
		approved bool
	}{
		{"unchanged", waiting, true},
		{"withdrawn spec", waiting[:1], false},
		{"nothing to apply", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proposal := ownRequest("node-4", tc.pending, noDemotion)
			if got := approvedRequest(proposal, []disruption.Disruption{*d}); got != tc.approved {
				t.Errorf("approved = %t, want %t", got, tc.approved)
			}
		})
	}
}

func TestAnApprovalForThisBootCountsRegardlessOfRequestOrder(t *testing.T) {
	requests := bootRequestFor(requestBootTime, true)
	requests = append(requests, bootRequestFor(requestBootTime, false)...)
	requests[0].Metadata.Name = "z"
	requests[1].Metadata.Name = "a"

	got := decideRebootRequest(requestingMachine(machine.RebootManual, nil), requestFacts(requestBootTime), turnGranted, requests)

	if !got.requestReboot {
		t.Errorf("got %s, want RebootRequested", got.condition.Reason)
	}
}

func TestARestartApprovalExcludesInputsForTheNextBoot(t *testing.T) {
	waiting := []machine.PendingDisruption{stagedCluster}
	want := ownRequest("node-4", waiting, noDemotion)
	spec := document{convergence: convergence{condition: api.Condition{Type: "SpecConverged"}, hash: "spec"}}
	release := document{convergence: convergence{condition: api.Condition{Type: "VersionConverged"}, hash: "release"}}

	got := ownRequest("node-4", waiting, noDemotion, spec, release)

	if *got != *want {
		t.Errorf("restart request = %+v, want %+v", got, want)
	}
}
