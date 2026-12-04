package main

// The CA's retries after the API server refuses a read or a write. A
// refused request changes no object, so no watch wakes the authority,
// and only the wait of caRetryWait brings the CA its next try.

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
)

func TestTheOperatorMintsTheCAAfterTheAPIServerRefusedTheFirstWrite(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		resource string
	}{
		{"the creation of the Secret", http.MethodPost, secretsStore},
		{"the creation of the ClusterTrustBundle", http.MethodPost, bundlesStore},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.refuse(c.method, c.resource, http.StatusInternalServerError)
				w.start(t)
				if got := bundleNames(w); len(got) != 0 {
					t.Fatalf("while the API server refuses %s the bundles are %v, want none", c.name, got)
				}

				w.api.refuse(c.method, c.resource, 0)
				time.Sleep(caRetryWait)
				w.waitForIdle()
				var secret corev1.Secret
				if !w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret) {
					t.Errorf("a wait of %s after the refusal ended, the operator has written no Secret %s", caRetryWait, caSecretName)
				}
				if got := bundleNames(w); len(got) != 1 {
					t.Errorf("a wait of %s after the refusal ended, the bundles are %v, want one", caRetryWait, got)
				}
			})
		})
	}
}

// The signer signs only from a CA that it read from the Secret, so a
// refused read of the Secret holds every request until the next read.
func TestTheSignerReadsTheCAAgainAfterARefusedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse(http.MethodGet, secretsStore, http.StatusInternalServerError)
		pod := clientPod("media", "player-0", "player")
		request := signedRequest(t, w, pod, requestFor(t, pod))
		if len(request.Status.Conditions) != 0 {
			t.Fatalf("while the API server refuses to read the CA the request has the conditions %+v, want none", request.Status.Conditions)
		}

		w.api.refuse(http.MethodGet, secretsStore, 0)
		time.Sleep(caRetryWait)
		w.waitForIdle()
		w.api.stored(t, requestsStore, request.Namespace, request.Name, &request)
		issuedCertificate(t, w, request)
	})
}

// The rotation starts with a write of the Secret. When the API server
// refuses that write, the CA keeps signing and is renewed at the next
// try.
func TestARotationStartsAfterTheAPIServerRefusedTheWriteOfTheSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first := bundleNames(w)
		w.api.refuse(http.MethodPut, secretsStore, http.StatusInternalServerError)
		time.Sleep(w.settings.caLifetime * 2 / 3)
		w.waitForIdle()
		if got := bundleNames(w); !slices.Equal(got, first) {
			t.Fatalf("while the API server refuses the Secret's write the bundles are %v, want the first %v alone", got, first)
		}

		w.api.refuse(http.MethodPut, secretsStore, 0)
		time.Sleep(caRetryWait)
		w.waitForIdle()
		if got := bundleNames(w); len(got) != 2 || !slices.Contains(got, first[0]) {
			t.Errorf("a wait of %s after the refusal ended, the bundles are %v, want the first %v and a new one", caRetryWait, got, first)
		}
	})
}

// A retired CA's bundle is deleted at the end of a rotation. When the
// API server refuses the delete, the operator deletes it at the next
// try.
func TestARetiredBundleIsDeletedAfterTheAPIServerRefusedTheDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first := bundleNames(w)
		s := w.settings
		time.Sleep(s.caLifetime * 2 / 3)
		w.waitForIdle()
		time.Sleep(s.bundlePropagation)
		w.waitForIdle()
		w.api.refuse(http.MethodDelete, bundlesStore, http.StatusInternalServerError)
		time.Sleep(s.leafLifetime + clockSkew)
		w.waitForIdle()
		if got := bundleNames(w); !slices.Contains(got, first[0]) {
			t.Fatalf("while the API server refuses the delete the bundles are %v, want the retired %s among them", got, first[0])
		}

		w.api.refuse(http.MethodDelete, bundlesStore, 0)
		time.Sleep(caRetryWait)
		w.waitForIdle()
		if got := bundleNames(w); len(got) != 1 || got[0] == first[0] {
			t.Errorf("a wait of %s after the refusal ended, the bundles are %v, want the new one alone", caRetryWait, got)
		}
	})
}
