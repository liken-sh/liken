package main

import (
	"testing"
	"testing/synctest"
)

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

// A Catalog whose namespace was secured before a restart stays secured
// until the signer's first list is answered.
func TestARestartKeepsGossipSecuredBeforeTheFirstList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		catalog := seedCatalog(cluster, "house", "house")
		secured := Condition{Type: catalogConditionGossipSecured, Status: ConditionTrue,
			Reason: gossipReasonMutualTLS, Message: "every member gossips over mutual TLS"}
		catalog.Status.Conditions = []Condition{secured}
		o := testOperator(t, cluster)
		o.authority = listingFacts{}

		o.pass()

		held := conditionOf(t, LibraryStatus{Conditions: cluster.catalogs["house"].Status.Conditions}, catalogConditionGossipSecured)
		if held.Status != ConditionTrue || held.Reason != gossipReasonMutualTLS {
			t.Errorf("GossipSecured = %+v, want it kept True with MutualTLS", held)
		}
	})
}

// Every member gets its certificate volumes, whatever the signer has
// said: before its first list, and on a cluster that does not serve
// certificates, where the member waits for a certificate and never
// gossips in plaintext.
func TestEveryMemberIsBuiltForMutualTLS(t *testing.T) {
	tests := []struct {
		name  string
		facts gossipAuthorityFacts
	}{
		{"before the first list", listingFacts{}},
		{"certificates not served", fakeFacts{}},
		{"certificates served", fakeFacts{isServed: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				seedCatalog(cluster, "house", "house")
				o := testOperator(t, cluster)
				o.authority = test.facts

				o.pass()

				progress := cluster.heldPod("house-progress-0")
				if progress == nil || !projectsStore(progress, gossipProgressStore) {
					t.Fatalf("progress copy = %+v, want one with a certificate volume", progress)
				}
			})
		})
	}
}

// On a cluster that does not serve certificates, the Catalog says so.
func TestACatalogWithNoCertificatesSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		seedCatalog(cluster, "house", "house")
		o := testOperator(t, cluster)
		o.authority = fakeFacts{}

		o.pass()

		condition := conditionOf(t, LibraryStatus{Conditions: cluster.catalogs["house"].Status.Conditions}, catalogConditionGossipSecured)
		if condition.Reason != gossipReasonCertificatesUnavailable {
			t.Errorf("GossipSecured = %+v, want CertificatesUnavailable", condition)
		}
	})
}
