package main

import (
	"errors"
	"testing"
	"testing/synctest"
)

// failingProgressReads is the reads of a new leader whose watch of the
// progress members has not read its collection yet.
type failingProgressReads struct{ listReads }

func (failingProgressReads) readProgressMembers() (*PodList, error) {
	return nil, errors.New("the progress member pods are not read yet")
}

// A leader that cannot read every member has no plan of the gossip
// modes, so it builds no pod with an agent: a pod built from no plan
// could run the wrong mode and replace a member that runs the right one.
func TestALeaderWithNoPlanReplacesNoMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		seedCatalog(cluster, "house", "house")
		stale := readyCatalogPod("house", "house")
		stale.Metadata.Labels[gossipModeLabelKey] = string(gossipMutualTLS)
		stale.Metadata.Annotations[templateHashAnnotation] = "stale"
		cluster.pods[stale.Metadata.Name] = stale
		o := testOperator(t, cluster)
		o.watched = failingProgressReads{listReads{client: o.client}}

		o.pass()

		held := cluster.heldPod(stale.Metadata.Name)
		if held == nil || held.Metadata.Annotations[templateHashAnnotation] != "stale" {
			t.Error("the leader replaced a member with no plan of the gossip modes")
		}
		if cluster.heldPod("house-progress-0") != nil {
			t.Error("the leader created a member with no plan of the gossip modes")
		}
	})
}

// listingFacts are a signer that has not had an answer to its first list
// of the requests.
type listingFacts struct{}

func (listingFacts) served() bool { return false }
func (listingFacts) listed() bool { return false }

// Until the signer's first list is answered, the operator does not know
// whether the cluster serves certificates, so a restart keeps the
// condition as it is and posts no GossipSecured Event.
func TestARestartPostsNoGossipSecuredEventBeforeTheFirstList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		seedCatalog(cluster, "house", "house")
		o := testOperator(t, cluster)
		o.authority = listingFacts{}

		o.pass()

		for _, event := range postedAbout(cluster, "Catalog", "house") {
			if event.Reason == gossipReasonCertificatesUnavailable || event.Reason == gossipReasonMutualTLS {
				t.Errorf("Event = %+v, want no GossipSecured Event before the first list", event)
			}
		}
	})
}
