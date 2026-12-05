package main

// The signer's handling of a status write that the API server refuses.

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// A conflict or an error of the API server does not settle the request,
// so the signer writes the status again after a wait, and the pod gets
// its certificate when the API server accepts the write.
func TestTheSignerWritesARefusedStatusAgain(t *testing.T) {
	cases := []struct {
		name   string
		status int
	}{
		{"a conflict", http.StatusConflict},
		{"an error of the API server", http.StatusInternalServerError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.api.refuse(http.MethodPut, requestsStore, c.status)
				pod := clientPod("media", "player-0", "player")
				request := signedRequest(t, w, pod, requestFor(t, pod))
				if len(request.Status.Conditions) != 0 {
					t.Fatalf("after a refused write the request has the conditions %+v, want none", request.Status.Conditions)
				}

				w.api.refuse(http.MethodPut, requestsStore, 0)
				time.Sleep(podcertificates.FirstRetry * 4)
				w.waitForIdle()
				w.api.stored(t, requestsStore, request.Namespace, request.Name, &request)
				issuedCertificate(t, w, request)
			})
		})
	}
}

// The API server answers a status write for a request that it deleted
// with NotFound. Nothing can be written for that request, so the signer
// stops trying it.
func TestTheSignerStopsWritingARequestThatIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse(http.MethodPut, requestsStore, http.StatusNotFound)
		pod := clientPod("media", "player-0", "player")
		signedRequest(t, w, pod, requestFor(t, pod))

		time.Sleep(5 * time.Minute)
		w.waitForIdle()
		if got := w.api.count(http.MethodPut, requestsStore); got != 1 {
			t.Errorf("the signer wrote the request's status %d times, want 1", got)
		}
	})
}

// After the eighth refused write the signer writes Failed, and the API
// server can refuse that write too. The signer then waits as it does
// after any other refused write, so a refusal that lasts several minutes
// costs one write each podcertificates.LongestRetry, and the request is issued when the
// API server accepts writes again.
func TestTheSignerWaitsWhenTheAPIServerRefusesTheWriteOfFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse(http.MethodPut, requestsStore, http.StatusInternalServerError)
		pod := clientPod("media", "player-0", "player")
		request := signedRequest(t, w, pod, requestFor(t, pod))

		time.Sleep(5 * time.Minute)
		w.waitForIdle()
		if got := w.api.count(http.MethodPut, requestsStore); got > 2*podcertificates.TriesToFail {
			t.Errorf("in five minutes of refusals the signer wrote the request's status %d times, want at most %d", got, 2*podcertificates.TriesToFail)
		}

		w.api.refuse(http.MethodPut, requestsStore, 0)
		time.Sleep(podcertificates.LongestRetry)
		w.waitForIdle()
		w.api.stored(t, requestsStore, request.Namespace, request.Name, &request)
		if got := conditionOfRequest(request); got.Type != certificatesv1.PodCertificateRequestConditionTypeIssued {
			t.Errorf("after the API server accepted writes again the request has the condition %+v, want Issued", got)
		}
	})
}

// A denial is written the same way as a certificate, so a refused write
// of Denied is tried again too, and the request is denied when the API
// server accepts the write.
func TestTheSignerWritesARefusedDenialAgain(t *testing.T) {
	cases := []struct {
		name    string
		allowed bool
		change  func(*corev1.Pod)
		reason  string
	}{
		{"a pod with no certificate volume", true, func(p *corev1.Pod) { p.Spec.Volumes = nil }, podcertificates.DenyNoProjection},
		{"a ServiceAccount that may not use the signer", false, func(*corev1.Pod) {}, denyNotPermitted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.api.allowed = func(string, string) bool { return c.allowed }
				w.api.refuse(http.MethodPut, requestsStore, http.StatusInternalServerError)
				pod := clientPod("media", "player-0", "player")
				request := requestFor(t, pod)
				c.change(&pod)
				request = signedRequest(t, w, pod, request)

				w.api.refuse(http.MethodPut, requestsStore, 0)
				time.Sleep(podcertificates.FirstRetry * 4)
				w.waitForIdle()
				w.api.stored(t, requestsStore, request.Namespace, request.Name, &request)
				if got := conditionOfRequest(request); got.Type != certificatesv1.PodCertificateRequestConditionTypeDenied || got.Reason != c.reason {
					t.Errorf("after the API server accepted writes again the request has the condition %+v, want Denied %s", got, c.reason)
				}
			})
		})
	}
}
