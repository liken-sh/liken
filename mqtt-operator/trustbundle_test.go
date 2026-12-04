package main

// status.trustBundle of a Broker, which a client operator copies into
// the clusterTrustBundle projection of its pods, and the
// ClusterTrustBundle that publishes the CA of an external Broker.

import (
	"testing"
	"testing/synctest"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const houseBundleName = "mqtt.liken.sh.media.house"

func TestAManagedBrokersTrustBundleSelectsTheSignersBundles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		got := w.broker(t, "media", "bus").Status.TrustBundle
		want := &trustBundle{SignerName: signerName,
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{bundleLabel: bundleLabelValue}}}
		if got == nil || got.Name != "" || got.SignerName != want.SignerName || got.LabelSelector.String() != want.LabelSelector.String() {
			t.Errorf("status.trustBundle is %+v, want %+v", got, want)
		}
	})
}

// externalBundle answers the ClusterTrustBundle of the Broker house,
// and whether it exists.
func externalBundle(t *testing.T, w *world) (certificatesv1.ClusterTrustBundle, bool) {
	t.Helper()
	var bundle certificatesv1.ClusterTrustBundle
	found := w.api.stored(t, bundlesStore, "", houseBundleName, &bundle)
	return bundle, found
}

func TestAnExternalBrokersCAIsPublishedInAClusterTrustBundle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		ca := newTestCA(t)
		w.putCAConfigMap(ca)
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()

		bundle, found := externalBundle(t, w)
		if !found {
			t.Fatalf("the operator published no ClusterTrustBundle %s", houseBundleName)
		}
		if bundle.Spec.SignerName != "" || bundle.Spec.TrustBundle != ca.pem {
			t.Errorf("the bundle has the signer %q and\n%s\nwant no signer and the CA of the ConfigMap broker-ca\n%s",
				bundle.Spec.SignerName, bundle.Spec.TrustBundle, ca.pem)
		}
		if got := w.broker(t, "media", "house").Status.TrustBundle; got == nil || got.Name != houseBundleName || got.SignerName != "" {
			t.Errorf("status.trustBundle is %+v, want the name %s alone", got, houseBundleName)
		}

		renewed := newTestCA(t)
		w.putCAConfigMap(renewed)
		w.waitForIdle()
		if bundle, _ := externalBundle(t, w); bundle.Spec.TrustBundle != renewed.pem {
			t.Errorf("after the ConfigMap changed, the bundle has\n%s\nwant the new CA\n%s", bundle.Spec.TrustBundle, renewed.pem)
		}
	})
}

func TestAnExternalBrokerWithNoCAHasNoTrustBundle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(externalBrokerAt("house", "mqtts://broker.example"))
		w.waitForIdle()
		if got := w.broker(t, "media", "house").Status.TrustBundle; got != nil {
			t.Errorf("status.trustBundle is %+v, want none, because the clients check the broker against the CAs of their image", got)
		}
		if _, found := externalBundle(t, w); found {
			t.Errorf("the operator published a ClusterTrustBundle for a Broker that names no CA")
		}
	})
}

// A ClusterTrustBundle cannot have a namespaced owner, so the garbage
// collector does not delete it with the Broker, and the operator does.
func TestTheOperatorDeletesTheBundleOfABrokerThatNoLongerNamesTheCA(t *testing.T) {
	cases := []struct {
		name   string
		change func(*world)
	}{
		{"a Broker with no CA", func(w *world) { w.putBroker(externalBrokerAt("house", "mqtts://broker.example")) }},
		{"a managed Broker", func(w *world) { w.putBroker(managedBroker("house")) }},
		{"a deleted Broker", func(w *world) { w.api.remove(brokersStore, "media", "house") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.putCAConfigMap(newTestCA(t))
				w.putBroker(tlsBroker("house"))
				w.waitForIdle()
				c.change(w)
				w.waitForIdle()
				if _, found := externalBundle(t, w); found {
					t.Errorf("after %s, the ClusterTrustBundle %s exists, want it deleted", c.name, houseBundleName)
				}
			})
		})
	}
}

// A bundle of that name that the operator did not create stays as it
// is, and the Broker names no bundle.
func TestTheOperatorLeavesABundleItDidNotCreate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(bundlesStore, certificatesv1.ClusterTrustBundle{
			TypeMeta:   metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
			ObjectMeta: metav1.ObjectMeta{Name: houseBundleName},
			Spec:       certificatesv1.ClusterTrustBundleSpec{TrustBundle: "a person's"},
		})
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()
		if bundle, _ := externalBundle(t, w); bundle.Spec.TrustBundle != "a person's" {
			t.Errorf("the bundle %s has\n%s\nwant the person's bundle unchanged", houseBundleName, bundle.Spec.TrustBundle)
		}
		if got := w.broker(t, "media", "house").Status.TrustBundle; got != nil {
			t.Errorf("status.trustBundle is %+v, want none while another bundle has the name", got)
		}
	})
}
