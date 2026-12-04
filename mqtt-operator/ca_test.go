package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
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

func trustedOf(t *testing.T, w *world) string {
	t.Helper()
	var deployment appsv1.Deployment
	w.api.stored(t, deploymentsStore, "media", "bus", &deployment)
	return deployment.Spec.Template.Annotations[trustedAnnotation]
}

func TestARotationPublishesTheNewCABeforeItSignsAndRetiresTheOldOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		first := bundleNames(w)
		s := testSettings()

		// The CA renews at two thirds of its lifetime.
		time.Sleep(s.caLifetime * 2 / 3)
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

		time.Sleep(s.bundlePropagation)
		w.waitForIdle()
		pod = clientPod("media", "player-1", "player")
		after := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
		if slices.Equal(before.AuthorityKeyId, after.AuthorityKeyId) {
			t.Errorf("after the propagation the signer still signs from the old CA")
		}

		time.Sleep(s.leafLifetime + clockSkew)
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
