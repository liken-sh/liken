package main

// A person sets the annotation mqtt.liken.sh/compromised on the CA's
// Secret when its key is compromised. The operator replaces every CA at
// once, and every certificate of the old CAs stops working.

import (
	"slices"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/events"
)

// markCompromised sets the compromise annotation on the CA's Secret.
func markCompromised(t *testing.T, w *world) {
	t.Helper()
	var secret corev1.Secret
	if !w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret) {
		t.Fatalf("the operator wrote no Secret %s", caSecretName)
	}
	secret.Annotations[compromiseAnnotation] = "true"
	w.api.put(secretsStore, secret)
	w.waitForIdle()
}

// secretReasons answers the reasons of the Events on the CA's Secret.
func secretReasons(recorded []events.Event) []string {
	var reasons []string
	for _, event := range recorded {
		reasons = append(reasons, event.Reason)
	}
	return reasons
}

func TestACompromiseReplacesTheCAAndRemovesTheOldBundleAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first := bundleNames(w)
		firstCA := issuingCA(t, w)
		markCompromised(t, w)

		if got := bundleNames(w); len(got) != 1 || got[0] == first[0] {
			t.Errorf("after the compromise the bundles are %v, want one new bundle in place of %v", got, first)
		}
		if issuingCA(t, w).Equal(firstCA) {
			t.Errorf("after the compromise the signer signs from the compromised CA")
		}
		var secret corev1.Secret
		w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret)
		if _, found := secret.Annotations[compromiseAnnotation]; found {
			t.Errorf("after the compromise the Secret has the annotation %s, want it removed", compromiseAnnotation)
		}
	})
}

// The operator may not delete a client's pod, so it posts a warning
// that asks a person to delete each pod with a certificate of the
// compromised CA.
func TestACompromiseAsksAPersonToRestartTheClientPods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		markCompromised(t, w)

		recorded := w.api.recorded.About("Secret", caSecretName)
		restart := slices.IndexFunc(recorded, func(e events.Event) bool { return e.Reason == reasonCACompromiseRestartPods })
		if restart < 0 || recorded[restart].Type != "Warning" {
			t.Fatalf("the Secret's Events have the reasons %v, want a warning %s", secretReasons(recorded), reasonCACompromiseRestartPods)
		}
		if !slices.Contains(secretReasons(recorded), "CACompromiseHandled") {
			t.Errorf("the Secret's Events have the reasons %v, want CACompromiseHandled", secretReasons(recorded))
		}
	})
}

// Mosquitto reads its CA file only when it starts, and its template
// names the bundles, so each managed Broker's pod is replaced with no
// person's help.
func TestACompromiseReplacesEachBrokersPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		markCompromised(t, w)

		published := bundleNames(w)
		if got := trustedOf(t, w); len(published) != 1 || got != published[0] {
			t.Errorf("after the compromise the broker's pod trusts %q, want the new bundle %v alone", got, published)
		}
	})
}
