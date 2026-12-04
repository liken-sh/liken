package main

// status.trustBundle of a Broker, which a client operator copies into
// the clusterTrustBundle projection of its pods, and the
// ClusterTrustBundle that publishes the CA of an external Broker.

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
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
		house := w.broker(t, "media", "house")
		if got := house.Status.TrustBundle; got == nil || got.Name != houseBundleName || got.SignerName != "" {
			t.Errorf("status.trustBundle is %+v, want the name %s alone", got, houseBundleName)
		}
		if c := conditionOf(t, house, conditionTrustPublished); c.Status != conditions.True || c.Reason != reasonPublished || house.Status.Address == "" {
			t.Errorf("%s is %s %s %q with the address %q, want True %s and an address",
				conditionTrustPublished, c.Status, c.Reason, c.Message, house.Status.Address, reasonPublished)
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
		house := w.broker(t, "media", "house")
		if c := conditionOf(t, house, conditionTrustPublished); house.Status.TrustBundle != nil || house.Status.Address != "" ||
			c.Status != conditions.False || c.Reason != reasonNameInUse {
			t.Errorf("status.trustBundle is %+v, the address %q, and %s %s %s %q, want no bundle, no address, and False %s",
				house.Status.TrustBundle, house.Status.Address, conditionTrustPublished, c.Status, c.Reason, c.Message, reasonNameInUse)
		}
	})
}

// A client of an external Broker whose bundle is not published would
// check the broker against the CAs of its own image, which do not have
// the CA that the Broker names. So the Broker publishes no address
// until its bundle is published, and a client waits, as it waits for a
// Broker with no address.
func TestAnExternalBrokerWhoseCAIsNotPublishedHasNoAddress(t *testing.T) {
	long := strings.Repeat("h", 240)
	cases := []struct {
		name   string
		setup  func(*world)
		broker broker
		want   string
		status conditions.Status
	}{
		{"a bundle name that is too long", func(w *world) { w.putCAConfigMap(newTestCA(t)) }, tlsBroker(long),
			reasonNameTooLong, conditions.False},
		{"a CA ConfigMap that does not exist", func(*world) {}, tlsBroker("house"),
			reasonCertificateAuthorityUnavailable, conditions.False},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				c.setup(w)
				w.putBroker(c.broker)
				w.waitForIdle()
				b := w.broker(t, "media", c.broker.Name)
				if got := conditionOf(t, b, conditionTrustPublished); b.Status.Address != "" || b.Status.TrustBundle != nil ||
					got.Status != c.status || got.Reason != c.want {
					t.Errorf("the address is %q, status.trustBundle %+v, and %s %s %s %q, want no address, no bundle, and %s %s",
						b.Status.Address, b.Status.TrustBundle, conditionTrustPublished, got.Status, got.Reason, got.Message, c.status, c.want)
				}
				var reasons []string
				for _, event := range w.api.recorded.About(brokerKind, c.broker.Name) {
					reasons = append(reasons, event.Reason)
				}
				if !slices.Contains(reasons, c.want) {
					t.Errorf("the Broker's Events have the reasons %v, want %s", reasons, c.want)
				}
			})
		})
	}
}

func TestAnExternalBrokerGetsItsAddressWhenItsCAIsPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()
		w.putCAConfigMap(newTestCA(t))
		w.waitForIdle()
		house := w.broker(t, "media", "house")
		if house.Status.Address != "mqtts://broker.example:8883" || house.Status.TrustBundle == nil {
			t.Errorf("after the ConfigMap was created, the address is %q and status.trustBundle %+v, want both",
				house.Status.Address, house.Status.TrustBundle)
		}
	})
}

// Only an external Broker that names a CA has the condition, because
// no other Broker has a bundle to publish.
func TestABrokerThatNamesNoCAHasNoPublishedCondition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()
		w.putBroker(managedBroker("house"))
		w.waitForIdle()
		if _, found := conditions.Find(w.broker(t, "media", "house").Status.Conditions, conditionTrustPublished); found {
			t.Errorf("a managed Broker that was external has the condition %s, want none", conditionTrustPublished)
		}
	})
}

// The label app.kubernetes.io/managed-by=mqtt-operator can be on a
// bundle that another tool wrote, so the operator deletes only a bundle
// whose name it could have written.
func TestTheOperatorKeepsALabeledBundleWithAnotherName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(bundlesStore, certificatesv1.ClusterTrustBundle{
			TypeMeta: metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
			ObjectMeta: metav1.ObjectMeta{Name: "house-roots",
				Labels: map[string]string{managedByLabel: managedByValue}},
			Spec: certificatesv1.ClusterTrustBundleSpec{TrustBundle: "a person's"},
		})
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		var bundle certificatesv1.ClusterTrustBundle
		if !w.api.stored(t, bundlesStore, "", "house-roots", &bundle) {
			t.Errorf("the operator deleted the ClusterTrustBundle house-roots, which it could not have written")
		}
	})
}

// The clients keep the last CA that the owner gave while the ConfigMap
// is gone, so the Broker keeps its address and its bundle.
func TestAPublishedBundleStaysWhenItsConfigMapIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putCAConfigMap(newTestCA(t))
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()
		w.api.remove(configMapsStore, "media", "broker-ca")
		w.waitForIdle()
		house := w.broker(t, "media", "house")
		if c := conditionOf(t, house, conditionTrustPublished); c.Status != conditions.True || house.Status.Address == "" {
			t.Errorf("after the ConfigMap was deleted, %s is %s %s %q with the address %q, want True and the address",
				conditionTrustPublished, c.Status, c.Reason, c.Message, house.Status.Address)
		}
		if _, found := externalBundle(t, w); !found {
			t.Errorf("after the ConfigMap was deleted, the ClusterTrustBundle %s is gone, want it kept", houseBundleName)
		}
	})
}
