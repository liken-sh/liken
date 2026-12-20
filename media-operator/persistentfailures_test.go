package main

import (
	"net/http"
	"testing"
	"time"
)

func TestPersistentPairRetriesFailedReadsAndWrites(t *testing.T) {
	cases := []struct {
		name string
		fail func(*fakeCluster, persistentKind)
	}{
		{"reading a claim before creating it", func(c *fakeCluster, k persistentKind) {
			delete(c.claims, k.claim)
			c.fails[claimsPath("house")+"/"+k.claim] = true
		}},
		{"reading a pod before creating it", func(c *fakeCluster, k persistentKind) {
			delete(c.pods, k.pod)
			c.fails[podsPath("house")+"/"+k.pod] = true
		}},
		{"unreadable pod in the watch", func(c *fakeCluster, k persistentKind) {
			c.fails[podsPath("house")+"/"+k.pod] = true
		}},
		{"creating a claim", func(c *fakeCluster, k persistentKind) {
			delete(c.claims, k.claim)
			c.fails[claimsPath("house")] = true
		}},
		{"creating a pod", func(c *fakeCluster, k persistentKind) {
			delete(c.pods, k.pod)
			c.fails[podsPath("house")] = true
		}},
		{"restoring a label", func(c *fakeCluster, k persistentKind) {
			delete(c.pods[k.pod].Metadata.Labels, playbackLabelKey)
			c.podPatchFails = true
		}},
		{"deleting a stale pod", func(c *fakeCluster, k persistentKind) {
			c.pods[k.pod].Metadata.Annotations = nil
			c.podDeleteFails = true
		}},
		{"deleting a claim holder", func(c *fakeCluster, k persistentKind) {
			c.claims[k.claim].Metadata.Annotations = nil
			c.claims[k.claim].Status = &ResourceClaimStatus{ReservedFor: []ClaimConsumer{{Resource: "other"}, {Resource: podsResource, Name: k.pod}}}
			c.podDeleteFails = true
		}},
		{"deleting an ended pod", func(c *fakeCluster, k persistentKind) {
			endPod(c.pods[k.pod], podFailed, "Evicted", time.Now().Add(-time.Hour), "")
			c.podDeleteFails = true
		}},
		{"recreating an ended pod", func(c *fakeCluster, k persistentKind) {
			endPod(c.pods[k.pod], podFailed, "Evicted", time.Now().Add(-time.Hour), "")
			c.fails[podsPath("house")] = true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := persistentKinds[0]
			c := newFakeCluster()
			media := testOperator(t, c, make(chan struct{}, 1))
			reconcile := k.seed(t, c, media)
			tc.fail(c, k)
			mustFail(t, reconcile())
			c.fails = map[string]bool{}
			c.podDeleteFails = false
			c.podPatchFails = false
			mustSucceed(t, reconcile())
			mustSucceed(t, reconcile())
			mustMatch(t, c.claims[k.claim] != nil, true)
			mustMatch(t, c.pods[k.pod].Metadata.Labels[playbackLabelKey], idleLabelValue)
		})
	}
}

func TestPersistentPairWaitsForADeleteOutsideTheView(t *testing.T) {
	for _, remove := range []string{"claim", "pod"} {
		t.Run(remove, func(t *testing.T) {
			k := persistentKinds[0]
			c := newFakeCluster()
			media := testOperator(t, c, make(chan struct{}, 1))
			reconcile := k.seed(t, c, media)
			c.unseen = map[string]bool{k.claim: true, k.pod: true}
			objects := map[string]*ObjectMeta{"claim": &c.claims[k.claim].Metadata, "pod": &c.pods[k.pod].Metadata}
			objects[remove].DeletionTimestamp = "2026-12-01T00:00:00Z"
			c.claims[k.claim].Metadata.Annotations = nil
			mustSucceed(t, reconcile())
			mustMatch(t, countMethod(c.requests, http.MethodDelete), 0)
			mustMatch(t, countMethod(c.requests, http.MethodPost), 0)
		})
	}
}

func TestAnEndedPodCanLingerAfterTheRecreateRequest(t *testing.T) {
	k := persistentKinds[0]
	c := newFakeCluster()
	media := testOperator(t, c, make(chan struct{}, 1))
	reconcile := k.seed(t, c, media)
	endPod(c.pods[k.pod], podFailed, "Evicted", time.Now().Add(-time.Hour), "")
	c.podsLinger[k.pod] = true
	mustSucceed(t, reconcile())
	mustMatch(t, c.pods[k.pod].Metadata.deleting(), true)
	delete(c.pods, k.pod)
	mustSucceed(t, reconcile())
	mustMatch(t, c.pods[k.pod].Metadata.deleting(), false)
}
