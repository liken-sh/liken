package main

import (
	"crypto/x509"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// bundleNames answers the names of the published bundles, sorted.
func bundleNames(w *world) []string {
	var names []string
	for _, bundle := range w.api.all(bundlesStore) {
		names = append(names, bundle["metadata"].(map[string]any)["name"].(string))
	}
	slices.Sort(names)
	return names
}

// issuingCA answers the CA that signs now, from the CA's Secret.
func issuingCA(t *testing.T, w *world) *x509.Certificate {
	t.Helper()
	var secret corev1.Secret
	if !w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret) {
		t.Fatalf("the operator wrote no Secret %s", caSecretName)
	}
	state, err := decodeCAState(secret.Data, secret.Annotations)
	if err != nil {
		t.Fatalf("decoding the CA: %v", err)
	}
	return state.issuing.cert
}

func trustedOf(t *testing.T, w *world) string {
	t.Helper()
	var statefulSet appsv1.StatefulSet
	w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet)
	return statefulSet.Spec.Template.Annotations[trustedAnnotation]
}

func TestARotationPublishesTheNewCABeforeItSignsAndRetiresTheOldOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		first := bundleNames(w)
		firstCA := issuingCA(t, w)
		s := testSettings()

		// The CA renews at two thirds of its lifetime.
		time.Sleep(s.caLifetime*2/3 - time.Hour)
		w.waitForIdle()
		if got := bundleNames(w); !slices.Equal(got, first) {
			t.Fatalf("an hour before two thirds of the CA's lifetime the bundles are %v, want the first %v alone", got, first)
		}
		time.Sleep(time.Hour)
		w.waitForIdle()
		publishing := bundleNames(w)
		if len(publishing) != 2 || !slices.Contains(publishing, first[0]) {
			t.Fatalf("while the new CA is published, the bundles are %v, want the first %v and a new one", publishing, first)
		}
		if got := trustedOf(t, w); got != publishing[0]+","+publishing[1] {
			t.Errorf("the broker's pod trusts %q, want both bundles, so the pod was replaced", got)
		}
		pod := clientPod("media", "player-0", "player")
		before := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
		if !slices.Equal(before.AuthorityKeyId, firstCA.SubjectKeyId) {
			t.Errorf("while the new CA is published, the signer signs from a CA other than the first")
		}

		time.Sleep(s.bundlePropagation)
		w.waitForIdle()
		pod = clientPod("media", "player-1", "player")
		after := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
		if slices.Equal(before.AuthorityKeyId, after.AuthorityKeyId) {
			t.Errorf("after the propagation the signer still signs from the old CA")
		}
		if got := bundleNames(w); !slices.Equal(got, publishing) {
			t.Errorf("while certificates of the old CA are valid the bundles are %v, want both %v", got, publishing)
		}

		time.Sleep(s.leafLifetime)
		w.waitForIdle()
		if got := bundleNames(w); !slices.Equal(got, publishing) {
			t.Errorf("a minute before the last old certificate expired the bundles are %v, want both %v", got, publishing)
		}

		time.Sleep(clockSkew)
		w.waitForIdle()
		if got := bundleNames(w); len(got) != 1 || got[0] == first[0] {
			t.Errorf("after the last old certificate expired the bundles are %v, want the new one alone", got)
		}
		var secret corev1.Secret
		w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret)
		if got := secret.Annotations[caStepAnnotation]; got != caSteady {
			t.Errorf("the rotation ended in the step %s, want %s", got, caSteady)
		}
	})
}

func TestADeletedCASecretStartsARotationThatKeepsTheOldBundle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first := bundleNames(w)
		w.api.remove(secretsStore, operatorNamespace, caSecretName)
		w.waitForIdle()
		if got := bundleNames(w); len(got) != 2 || !slices.Contains(got, first[0]) {
			t.Errorf("after the Secret was deleted the bundles are %v, want the old one and a new one", got)
		}
	})
}

// A deleted Secret takes the CA's key with it, so no CA signs until the
// new one has waited out the propagation. A broker's pod replaced in
// that time would wait for its certificate until the new CA signs. So
// the broker keeps its pod, and the pod is replaced when the new CA
// signs, and gets its certificate at once.
func TestADeletedCASecretKeepsEachBrokersPodUntilTheNewCASigns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		before := trustedOf(t, w)
		w.api.remove(secretsStore, operatorNamespace, caSecretName)
		w.waitForIdle()
		if got := trustedOf(t, w); got != before {
			t.Errorf("while no CA signs, the broker's pod trusts %q, want %q, so the pod was kept", got, before)
		}

		time.Sleep(w.settings.bundlePropagation)
		w.waitForIdle()
		published := bundleNames(w)
		if got := trustedOf(t, w); got != strings.Join(published, ",") {
			t.Errorf("after the new CA signs, the broker's pod trusts %q, want every bundle %v", got, published)
		}
		pod := clientPod("media", "bus-1", "bus")
		pod.Labels = map[string]string{brokerLabel: "bus"}
		issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
	})
}

// caSecretOf encodes the state into the CA's Secret.
func caSecretOf(t *testing.T, state caState) *corev1.Secret {
	t.Helper()
	data, annotations, err := state.encode(nil)
	if err != nil {
		t.Fatalf("encoding the CA: %v", err)
	}
	return &corev1.Secret{Data: data, ObjectMeta: metav1.ObjectMeta{Annotations: annotations}}
}

// The pass reads the CA's Secret and the bundles from two watches, and
// either can be behind the other.
func TestACASignsOnlyWhileTheCachedSecretNamesAnIssuingCAForEachBundle(t *testing.T) {
	s := testSettings()
	mint := func() *caPair {
		ca, err := mintCA(s.caKeyType, s.caLifetime, time.Now())
		if err != nil {
			t.Fatalf("minting a CA: %v", err)
		}
		return ca
	}
	old, next := mint(), mint()
	oldBundle, nextBundle := bundleName(old.serial()), bundleName(next.serial())
	cases := []struct {
		name    string
		secret  *caState
		bundles []string
		signs   bool
	}{
		{"the Secret has the issuing CA of every bundle", &caState{step: caSteady, issuing: old}, []string{oldBundle}, true},
		{"the Secret has a next CA beside the issuing one", &caState{step: caPublishing, issuing: old, next: next}, []string{nextBundle, oldBundle}, true},
		{"the Secret is absent", nil, []string{oldBundle}, false},
		{"the Secret has no issuing CA", &caState{step: caPublishing, next: next, retired: []*x509.Certificate{old.cert}}, []string{nextBundle, oldBundle}, false},
		{"a bundle names a CA that the cached Secret does not", &caState{step: caSteady, issuing: old}, []string{nextBundle, oldBundle}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := &operator{caSecret: func() (*corev1.Secret, bool) {
				if c.secret == nil {
					return nil, false
				}
				return caSecretOf(t, *c.secret), true
			}}
			if got := o.caSigns(c.bundles); got != c.signs {
				t.Errorf("caSigns is %t, want %t", got, c.signs)
			}
		})
	}
}

// Each CA is published in its own ClusterTrustBundle. The API server
// requires the name of a bundle with a signer name to start with that
// name, with ':' in place of '/', and each trust projection selects the
// signer's bundles by their label.
func TestTheCAsBundleIsOneThatProjectionsSelect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		bundles := w.api.all(bundlesStore)
		if len(bundles) != 1 {
			t.Fatalf("the operator published %d bundles, want 1", len(bundles))
		}
		metadata := bundles[0]["metadata"].(map[string]any)
		spec := bundles[0]["spec"].(map[string]any)
		if name := metadata["name"].(string); !strings.HasPrefix(name, "mqtt.liken.sh:client:") {
			t.Errorf("the bundle is named %s, want a name that starts with mqtt.liken.sh:client:", name)
		}
		if labels, _ := metadata["labels"].(map[string]any); labels[bundleLabel] != bundleLabelValue {
			t.Errorf("the bundle has the labels %v, want %s=%s", labels, bundleLabel, bundleLabelValue)
		}
		if spec["signerName"] != signerName {
			t.Errorf("the bundle has the signer %v, want %s", spec["signerName"], signerName)
		}
	})
}

func TestCAKeyTypeChoosesTheCAsKey(t *testing.T) {
	for _, keyType := range []string{caKeyECDSAP384, caKeyMLDSA87} {
		t.Run(keyType, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.settings.caKeyType = keyType
				w.start(t)
				if got := caKeyType(issuingCA(t, w)); got != keyType {
					t.Errorf("the CA's key type is %s, want %s", got, keyType)
				}
			})
		})
	}
}

// A person moves the CA to another algorithm by a change of
// CA_KEY_TYPE, which starts a rotation.
func TestANewCAKeyTypeStartsARotation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first := bundleNames(w)
		w.stop()
		w.settings.caKeyType = caKeyMLDSA87
		w.start(t)
		if got := bundleNames(w); len(got) != 2 || !slices.Contains(got, first[0]) {
			t.Errorf("after CA_KEY_TYPE changed the bundles are %v, want the first %v and a new one", got, first)
		}
		time.Sleep(w.settings.bundlePropagation)
		w.waitForIdle()
		if got := caKeyType(issuingCA(t, w)); got != caKeyMLDSA87 {
			t.Errorf("after the propagation the signing CA's key type is %s, want %s", got, caKeyMLDSA87)
		}
	})
}
