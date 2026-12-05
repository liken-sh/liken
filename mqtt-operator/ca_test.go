package main

import (
	"crypto/x509"
	"encoding/pem"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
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
	return w.authority(t).Issuing.Certificate
}

// keyTypeOf is the key type of a CA, in the terms of CA_KEY_TYPE.
func keyTypeOf(cert *x509.Certificate) string {
	if cert.PublicKeyAlgorithm == x509.ECDSA {
		return podcertificates.ECDSAP384
	}
	return podcertificates.MLDSA87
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
		time.Sleep(s.certificates.CALifetime*2/3 - time.Hour)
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

		time.Sleep(s.certificates.BundlePropagation)
		w.waitForIdle()
		pod = clientPod("media", "player-1", "player")
		after := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
		if slices.Equal(before.AuthorityKeyId, after.AuthorityKeyId) {
			t.Errorf("after the propagation the signer still signs from the old CA")
		}
		if got := bundleNames(w); !slices.Equal(got, publishing) {
			t.Errorf("while certificates of the old CA are valid the bundles are %v, want both %v", got, publishing)
		}

		time.Sleep(s.certificates.LeafLifetime)
		w.waitForIdle()
		if got := bundleNames(w); !slices.Equal(got, publishing) {
			t.Errorf("a minute before the last old certificate expired the bundles are %v, want both %v", got, publishing)
		}

		time.Sleep(time.Minute)
		w.waitForIdle()
		if got := bundleNames(w); len(got) != 1 || got[0] == first[0] {
			t.Errorf("after the last old certificate expired the bundles are %v, want the new one alone", got)
		}
		var secret corev1.Secret
		w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret)
		if got := secret.Annotations[caAnnotationPrefix+"step"]; got != podcertificates.StepSteady {
			t.Errorf("the rotation ended in the step %s, want %s", got, podcertificates.StepSteady)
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

		time.Sleep(w.settings.certificates.BundlePropagation)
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

// mintCA makes a CA of the test settings' key type.
func mintCA(t *testing.T) *podcertificates.CA {
	t.Helper()
	s := testSettings().certificates
	ca, err := podcertificates.MintCA(s.CAKeyType, "mqtt.liken.sh client CA", s.CALifetime, time.Now())
	if err != nil {
		t.Fatalf("minting a CA: %v", err)
	}
	return ca
}

// caSecretOf is the CA's Secret with the issuing CA and the next CA,
// each of which can be nil. The test writes the keys of the Secret
// itself, because an upgrade of the operator reads the Secret that an
// earlier release wrote, so the keys must not change.
func caSecretOf(t *testing.T, annotations map[string]string, issuing, next *podcertificates.CA) corev1.Secret {
	t.Helper()
	data := map[string][]byte{}
	for name, ca := range map[string]*podcertificates.CA{"issuing": issuing, "next": next} {
		if ca == nil {
			continue
		}
		key, err := x509.MarshalPKCS8PrivateKey(ca.Key)
		if err != nil {
			t.Fatalf("encoding the key of the %s CA: %v", name, err)
		}
		data[name+".crt"] = podcertificates.EncodeCertificates(ca.Certificate)
		data[name+".key"] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})
	}
	return corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: caSecretName, Namespace: operatorNamespace, Annotations: annotations}, Data: data}
}

// The pass reads the CA's Secret and the bundles from two watches, and
// either can be behind the other. A Secret that does not decode signs
// nothing, and its error fails the pass, so the loop runs the pass again.
func TestACASignsOnlyWhileTheCachedSecretNamesAnIssuingCAForEachBundle(t *testing.T) {
	old, next := mintCA(t), mintCA(t)
	oldBundle := podcertificates.BundleName(signerName, old.Serial())
	nextBundle := podcertificates.BundleName(signerName, next.Serial())
	publishing := map[string]string{caAnnotationPrefix + "step": podcertificates.StepPublishing,
		caAnnotationPrefix + "published-at": time.Now().UTC().Format(time.RFC3339)}
	secret := func(annotations map[string]string, issuing, next *podcertificates.CA) *corev1.Secret {
		s := caSecretOf(t, annotations, issuing, next)
		return &s
	}
	broken := secret(nil, old, nil)
	broken.Data["issuing.crt"] = []byte("-----BEGIN CERTIFICATE-----\nbm90IGEgY2VydGlmaWNhdGU=\n-----END CERTIFICATE-----\n")
	cases := []struct {
		name    string
		secret  *corev1.Secret
		bundles []string
		signs   bool
		fails   bool
	}{
		{"the Secret has the issuing CA of every bundle", secret(nil, old, nil), []string{oldBundle}, true, false},
		{"the Secret has a next CA beside the issuing one", secret(publishing, old, next), []string{nextBundle, oldBundle}, true, false},
		{"the Secret is absent", nil, []string{oldBundle}, false, false},
		{"the Secret has no issuing CA", secret(publishing, nil, next), []string{nextBundle}, false, false},
		{"a bundle names a CA that the cached Secret does not", secret(nil, old, nil), []string{nextBundle, oldBundle}, false, false},
		{"the Secret's issuing CA does not decode", broken, []string{oldBundle}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := &operator{settings: testSettings(), caSecret: func() (*corev1.Secret, bool) { return c.secret, c.secret != nil }}
			signs, err := o.caSigns(c.bundles)
			if signs != c.signs || (err != nil) != c.fails {
				t.Errorf("caSigns answered %t and the error %v, want %t and an error: %t", signs, err, c.signs, c.fails)
			}
		})
	}
}

// The annotations of the CA's Secret keep the names that mqtt-operator
// has always written, so a rotation that was in progress when the
// operator was upgraded continues.
func TestARotationInProgressContinuesFromTheSecretsAnnotations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		old, next := mintCA(t), mintCA(t)
		w.api.put(secretsStore, caSecretOf(t, map[string]string{
			caAnnotationPrefix + "step":         podcertificates.StepPublishing,
			caAnnotationPrefix + "published-at": time.Now().UTC().Format(time.RFC3339),
		}, old, next))
		w.start(t)
		if got := issuingCA(t, w); !got.Equal(old.Certificate) {
			t.Fatalf("during the propagation the signer signs from the CA %s, want the old CA %s", got.SerialNumber.Text(16), old.Serial())
		}

		time.Sleep(w.settings.certificates.BundlePropagation)
		w.waitForIdle()
		if got := issuingCA(t, w); !got.Equal(next.Certificate) {
			t.Errorf("after the propagation the signer signs from the CA %s, want the next CA %s", got.SerialNumber.Text(16), next.Serial())
		}
		want := []string{podcertificates.BundleName(signerName, next.Serial()), podcertificates.BundleName(signerName, old.Serial())}
		slices.Sort(want)
		if got := bundleNames(w); !slices.Equal(got, want) {
			t.Errorf("while the old CA's certificates are valid, the bundles are %v, want %v", got, want)
		}
	})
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
	for _, keyType := range []string{podcertificates.ECDSAP384, podcertificates.MLDSA87} {
		t.Run(keyType, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.settings.certificates.CAKeyType = keyType
				w.start(t)
				if got := keyTypeOf(issuingCA(t, w)); got != keyType {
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
		w.settings.certificates.CAKeyType = podcertificates.MLDSA87
		w.start(t)
		if got := bundleNames(w); len(got) != 2 || !slices.Contains(got, first[0]) {
			t.Errorf("after CA_KEY_TYPE changed the bundles are %v, want the first %v and a new one", got, first)
		}
		time.Sleep(w.settings.certificates.BundlePropagation)
		w.waitForIdle()
		if got := keyTypeOf(issuingCA(t, w)); got != podcertificates.MLDSA87 {
			t.Errorf("after the propagation the signing CA's key type is %s, want %s", got, podcertificates.MLDSA87)
		}
	})
}
