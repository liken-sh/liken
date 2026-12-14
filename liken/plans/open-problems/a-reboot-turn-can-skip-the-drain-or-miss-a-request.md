# A reboot turn can skip the drain or miss a request

Open bugs, recorded and reproduced by unit tests on 2026-12-14.

`machine-operator` can write a reboot intent without attempting to
evict a pod if a person kept the node cordoned across drains. It can
also decide the node is empty just as a pod lands on it. Both cases
bypass the wait that gives workloads time to move.

The operator can also uncordon a node when it cannot tell whether
another component holds the turn. In the opposite direction, a
`Manual` machine can wait for approval it already has because an
unapproved request for the same boot sorts first by name.

## Evidence

- In `machine-operator/drain.go:209-232`, `decideDrainStep` trusts
  `liken.sh/draining-since` on an unschedulable node. After five
  minutes it declares the node clear. Only `uncordonPatch` removes
  the timestamp. For a person's cordon, `decideUncordon` returns
  false (lines 307-334), so the next drain inherits the old deadline.
- In `machine-operator/drain.go:244-265`, `gateThroughDrain` lists
  pods before it patches the `Node`. It uses that list to decide
  whether the reboot can proceed after the patch.
- In `machine-operator/reconcile.go:279-291,403-427`, `reconcile`
  logs an error from `requests` but still computes holds from the
  empty result. It skips updating requests on error but can still
  remove its cordon. The [hold contract](../../docs/content/docs/concepts/how-liken-works.md)
  says the machine stays drained until the requester releases it.
- In `cluster-operator/requests.go:73-81`, `fleetRequests.open`
  includes every approved, unfinished request. In
  `machine-operator/requests.go:78-100`, `requestForBoot` takes the
  first matching request by name. In
  `machine-operator/rebootrequest.go:58-79`, `decideRebootRequest`
  checks only that request's approval.

The [troubleshooting guide](../../docs/content/docs/guides/troubleshoot.md#L67-L73)
and the [upgrade skill](../../skills/upgrade/SKILL.md#L110-L118)
give 40 seconds of silence as the threshold for `Lost`. During a turn,
`effectivePhase` counts a silent machine as `Updating` for up to ten
minutes from the grant (`cluster-operator/phase.go:22-35` and
`cluster-operator/rollout.go:103-107`). Run
`go test -run '^TestDecideFleetTreatsSilenceAfterARebootGrantAsRebooting$' ./cluster-operator`
from `liken/` to see the rule at three minutes.

## The reproduction

At `b673d51a1`, save this as `liken/machine-operator/turn_review_test.go`.
From `liken/`, run

```sh
go test -count=1 -run 'Test(NewDrainAfterHumanCordon|LaterApproval|ReviewPodArrivesAtCordon|ReviewUncertainHoldPreservesCordon)$' ./machine-operator
```

The first test starts with an expired drain on a node a person
cordoned. It shows the operator an empty request list for one pass,
then exposes the fixture's granted reboot request with the pod still
present. The second gives the machine an approved request and then
an unapproved one that sorts first. The third adds a pod during the
cordon patch. The last returns HTTP 500 for the request list and
checks the outgoing patch. It establishes that the operator tried to
uncordon the node. It did not run a firmware update or establish
that a requester actually held the turn.

```go
package main

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestNewDrainAfterHumanCordon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		n := expiredDrainNode()
		meta := n["metadata"].(map[string]any)
		delete(meta["annotations"].(map[string]any), cordonedAnnotation)
		fake := newGrantedTurnAPI(t, n)
		idle := true
		client, recorder, _ := recordingClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if idle && r.Method == http.MethodGet && r.URL.Path == kubernetes.DisruptionsPath {
				io.WriteString(w, `{"items":[]}`)
				return
			}
			fake.ServeHTTP(w, r)
		}))
		r := &reader{client: client, recorder: recorder}
		rebootPass(t, r)
		if slices.Contains(fake.Requests(), "PATCH /api/v1/nodes/node-1") {
			t.Fatal("idle pass patched the Node, apply that patch before testing the next turn")
		}
		idle = false
		rebootPass(t, r)
		intent, err := machine.ReadRebootIntent(operatorRunDir)
		evicted := slices.Contains(fake.Requests(), webEviction)
		if err != nil || intent != nil || !evicted {
			t.Errorf("intent = %t, err = %v, eviction = %t", intent != nil, err, evicted)
		}
	})
}

func TestLaterApproval(t *testing.T) {
	requests := bootRequestFor(requestBootTime, true)
	requests = append(requests, bootRequestFor(requestBootTime, false)...)
	requests[0].Metadata.Name = "z"
	requests[1].Metadata.Name = "a"
	m := requestingMachine(machine.RebootManual, nil)
	got := decideRebootRequest(m, requestFacts(requestBootTime), turnGranted, requests)
	if !got.requestReboot {
		t.Errorf("got %s, want RebootRequested", got.condition.Reason)
	}
}

func TestReviewPodArrivesAtCordon(t *testing.T) {
	fake := &drainAPI{}
	h := fake.handler()
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			fake.pods = []kubernetes.Pod{pod("web", "default")}
		}
		h.ServeHTTP(w, r)
	}))
	conv := gateThroughDrain(&reader{client: c}, drainNode(false, false, ""),
		rebootingConvergence(), drainNow, machineEvents{}, &passOutcome{})
	if conv.requestReboot && len(fake.pods) > 0 {
		t.Errorf("allowed reboot with a newly bound pod and %d evictions", len(fake.evictions))
	}
}

func TestReviewUncertainHoldPreservesCordon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prepareReboot(t)
		fake := newGrantedTurnAPI(t, expiredDrainNode())
		h := refusingOnce(fake, http.MethodGet, kubernetes.DisruptionsPath)
		c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch && r.URL.Path == nodesPath+"/node-1" {
				body, _ := io.ReadAll(r.Body)
				if bytes.Contains(body, []byte(`"unschedulable":false`)) {
					t.Error("uncordoned a granted node with unknown holds")
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
			h.ServeHTTP(w, r)
		}))
		rebootPass(t, &reader{client: c})
	})
}
```

```text
--- FAIL: TestNewDrainAfterHumanCordon (0.02s)
    turn_review_test.go:40: intent = true, err = <nil>, eviction = false
--- FAIL: TestLaterApproval (0.00s)
    turn_review_test.go:53: got RebootPending, want RebootRequested
--- FAIL: TestReviewPodArrivesAtCordon (0.00s)
    turn_review_test.go:69: allowed reboot with a newly bound pod and 0 evictions
--- FAIL: TestReviewUncertainHoldPreservesCordon (0.00s)
    turn_review_test.go:82: uncordoned a granted node with unknown holds
```

The test is not in the tree, because a failing test cannot land on
`main`.

## What a fix has to decide

What must the machine verify before it acts on a turn?

- Keep the five-minute deadline for each drain. Clear the timestamp
  independently of the cordon when the turn ends, or record which
  turn started the timer so a missed cleanup cannot shorten the next
  drain. Leave a person's cordon in place.
- After claiming the turn and cordoning, read the pods again.
  Decide whether to check again before writing intent or publishing
  `Held`. A fresh read narrows the window for a late binding but
  cannot prevent one.
- When the list fails, preserve the cordon and defer disruption
  until a retry succeeds, or require a fresh read before acting.
  Decide how to recognize clusters that predate the API.
  `machine-operator/requests.go:53-66` also treats HTTP 403 and 404
  as an empty list.
- Honor any approved request for this boot, or require both
  operators to choose the same request before granting a turn.
