package main

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
)

// The pass waits until every watch has read its collection, including
// the watches that only the authority acts on. So when one of those is
// the last to read, its first read starts the pass. A copy of the
// operator that starts after an earlier copy has made the CA then
// writes a Broker created while no copy ran, with no later change to
// any object.
func TestThePassRunsWhenTheLastWatchToReadIsTheAuthoritys(t *testing.T) {
	cases := []struct {
		name          string
		resource      string
		fieldSelector string
	}{
		{"the CA's Secret", secretsStore, "metadata.name=" + caSecretName},
		{"the signer's requests", "certificates.k8s.io/v1/podcertificaterequests", signerSelector},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.stop()
				w.putBroker(managedBroker("bus"))
				w.api.refuseSelected("GET", tc.resource, tc.fieldSelector, http.StatusServiceUnavailable)
				w.start(t)
				var statefulSet appsv1.StatefulSet
				if w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
					t.Fatal("the pass wrote the StatefulSet bus before every watch read its collection")
				}

				w.api.refuseSelected("GET", tc.resource, tc.fieldSelector, 0)
				time.Sleep(time.Minute)
				synctest.Wait()
				if !w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
					t.Error("a minute after the last watch read its collection, the StatefulSet bus does not exist, want it written")
				}
			})
		})
	}
}

// When the API server refuses the first watch of the Brokers, the store
// has the list but is not synced, so the pass waits. The pass runs when
// the API server accepts a watch, with no change to any object.
func TestThePassRunsWhenARefusedWatchIsAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.stop()
		w.putBroker(managedBroker("bus"))
		w.api.refuseWatches(brokersStore, http.StatusServiceUnavailable)
		w.start(t)
		var statefulSet appsv1.StatefulSet
		if w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
			t.Fatal("the pass wrote the StatefulSet bus while the API server refused the watch of the Brokers")
		}

		w.api.refuseWatches(brokersStore, 0)
		time.Sleep(time.Minute)
		synctest.Wait()
		if !w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
			t.Error("a minute after the API server accepted the watch of the Brokers, the StatefulSet bus does not exist, want it written")
		}
	})
}
