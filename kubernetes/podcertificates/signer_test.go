package podcertificates_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// The signer mints the CA on its first round, publishes it, and signs a
// leaf for the lesser of its setting and the request's maximum, with
// what the decision put in it.
func TestTheSignerIssuesTheLeafThatTheDecisionNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Issue(podcertificates.ServiceAccountLeaf("test.liken.sh", namespace, "test-api", "test-api", "localhost"))
		}
		w.start(t)
		pod := podcertificatestest.Pod(namespace, "test-api-0", "test-api", signerName)
		request := podcertificatestest.Request(pod, signerName)
		day := int32(86400)
		request.Spec.MaxExpirationSeconds = &day
		w.api.putPod(pod)
		w.api.putRequest(request)
		w.signer.Wake()
		synctest.Wait()

		leaf := w.issuedLeaf(t, w.api.request(t, request))
		if got := leaf.NotAfter.Sub(leaf.NotBefore); got != 24*time.Hour {
			t.Errorf("the leaf lasts %s, want the request's 24h", got)
		}
		if leaf.Subject.CommonName != "system:serviceaccount:liken-system:test-api" ||
			leaf.URIs[0].String() != "spiffe://test.liken.sh/ns/liken-system/sa/test-api" ||
			fmt.Sprint(leaf.DNSNames) != "[test-api localhost]" || len(leaf.ExtKeyUsage) != 2 {
			t.Errorf("the leaf names %q %v %v with %v, want test-api's serving leaf",
				leaf.Subject.CommonName, leaf.URIs, leaf.DNSNames, leaf.ExtKeyUsage)
		}
		if got := w.reasons("Secret", secretName); got != "TestCAMinted" {
			t.Errorf("the Secret has the Events %q, want TestCAMinted", got)
		}
		secret := w.api.secret(namespace, secretName)
		if secret.Annotations[annotationPrefix+"step"] != podcertificates.StepSteady {
			t.Errorf("the Secret has the annotations %v, want %sstep=Steady", secret.Annotations, annotationPrefix)
		}
		if fmt.Sprint(w.issued) != "[test-api-0-api]" || fmt.Sprint(w.steps[len(w.steps)-1]) != podcertificates.StepSteady {
			t.Errorf("the reports are issued %v and steps %v, want the request issued and the step Steady", w.issued, w.steps)
		}
	})
}

// The signer refuses a request for good only for a fact about the pod
// that the API server serves, and posts an Event on the pod. A request
// from another node posts none, because that node's kubelet sent it.
func TestTheSignerDeniesARequestThatThePodDoesNotSupport(t *testing.T) {
	cases := []struct {
		name      string
		edit      func(pod *corev1.Pod, request *certificatesv1.PodCertificateRequest)
		absent    bool
		want      string
		wantEvent string
	}{
		{name: "a pod that does not exist", absent: true, want: "Denied PodGone"},
		{name: "a pod of another uid", edit: func(pod *corev1.Pod, _ *certificatesv1.PodCertificateRequest) { pod.UID = "another" },
			want: "Denied PodGone"},
		{name: "a pod that is being deleted", edit: func(pod *corev1.Pod, _ *certificatesv1.PodCertificateRequest) {
			pod.DeletionTimestamp = &metav1.Time{Time: time.Now()}
		}, want: "Denied PodGone", wantEvent: "TestAPICertificateDenied"},
		{name: "a request from another node", edit: func(_ *corev1.Pod, request *certificatesv1.PodCertificateRequest) {
			request.Spec.NodeName = "node-2"
		}, want: "Denied WrongNode"},
		{name: "a request for another ServiceAccount", edit: func(_ *corev1.Pod, request *certificatesv1.PodCertificateRequest) {
			request.Spec.ServiceAccountName = "default"
		}, want: "Denied WrongServiceAccount", wantEvent: "TestAPICertificateDenied"},
		{name: "a pod with no projection of the signer", edit: func(pod *corev1.Pod, _ *certificatesv1.PodCertificateRequest) {
			pod.Spec.Volumes = []corev1.Volume{{Name: "scratch"}}
		}, want: "Denied NoProjection", wantEvent: "TestAPICertificateDenied"},
		{name: "a pod that is not bound to a node", edit: func(pod *corev1.Pod, _ *certificatesv1.PodCertificateRequest) {
			pod.Spec.NodeName = ""
		}, want: "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				pod := clientPod("player-0")
				request := podcertificatestest.Request(pod, signerName)
				if c.edit != nil {
					c.edit(pod, request)
				}
				if !c.absent {
					w.api.putPod(pod)
				}
				w.api.putRequest(request)
				w.signer.Wake()
				synctest.Wait()

				if got := condition(w.api.request(t, request)); got != c.want {
					t.Errorf("the request is %s, want %s", got, c.want)
				}
				if got := w.reasons("Pod", pod.Name); got != c.wantEvent {
					t.Errorf("the pod has the Events %q, want %q", got, c.wantEvent)
				}
			})
		})
	}
}

// A pod that has the request's name and another uid replaced the pod
// that sent the request, such as a pod that was deleted and created
// again. The denial is not about the replacement, so the signer reports
// it with no pod.
func TestADenialForAReplacedPodReportsNoPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("player-0")
		request := podcertificatestest.Request(pod, signerName)
		pod.UID = "replacement"
		w.api.putPod(pod)
		w.api.putRequest(request)
		w.signer.Wake()
		synctest.Wait()

		want := request.Name + " Denied PodGone no pod"
		if fmt.Sprint(w.refused) != "["+want+"]" {
			t.Errorf("the signer reported %v, want [%s]", w.refused, want)
		}
	})
}

// The decision can deny a request, or ask for a retry. The signer writes
// Failed on the eighth try, after it reads the request again.
func TestTheDecisionDeniesOrRetries(t *testing.T) {
	cases := []struct {
		name     string
		decision podcertificates.Decision
		wait     time.Duration
		want     string
		wantPod  string
	}{
		{"a denial", podcertificates.Deny("NotPermitted", "the ServiceAccount may not use the signer"), 0,
			"Denied NotPermitted", "TestAPICertificateDenied"},
		{"a retry for seven tries", podcertificates.Retry(errors.New("the ServiceAccount is not in the cache")), time.Minute,
			"none", ""},
		{"a retry for eight tries", podcertificates.Retry(errors.New("the ServiceAccount is not in the cache")), 5 * time.Minute,
			"Failed SigningFailed", "TestAPICertificateFailed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
					return c.decision
				}
				w.start(t)
				request := w.submit(t, clientPod("player-0"))
				time.Sleep(c.wait)
				synctest.Wait()

				if got := condition(w.api.request(t, request)); got != c.want {
					t.Errorf("after %s the request is %s, want %s", c.wait, got, c.want)
				}
				if got := w.reasons("Pod", "player-0"); got != c.wantPod {
					t.Errorf("the pod has the Events %q, want %q", got, c.wantPod)
				}
			})
		})
	}
}

// A retry ends when the decision changes, and the pod gets its leaf.
func TestARetriedRequestIsIssuedWhenTheFactArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		var ready atomic.Bool
		w.config.Decide = func(_ context.Context, _ *certificatesv1.PodCertificateRequest, pod *corev1.Pod) podcertificates.Decision {
			if !ready.Load() {
				return podcertificates.Retry(errors.New("the ServiceAccount is not in the cache"))
			}
			return podcertificates.Issue(podcertificates.ServiceAccountLeaf("test.liken.sh", pod.Namespace, "player"))
		}
		w.start(t)
		request := w.submit(t, clientPod("player-0"))

		ready.Store(true)
		time.Sleep(podcertificates.FirstRetry)
		synctest.Wait()
		w.issuedLeaf(t, w.api.request(t, request))
	})
}

// A status write that the API server refuses does not settle the
// request, so the signer writes it again after the wait. A write for a
// request that is gone is not tried again.
func TestTheSignerWritesARefusedStatusAgain(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		wantWrites int
		want       string
	}{
		{"a conflict", http.StatusConflict, 2, "Issued Issued"},
		{"an error of the API server", http.StatusInternalServerError, 2, "Issued Issued"},
		{"a request that is gone", http.StatusNotFound, 1, "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				status := "PUT /apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api/status"
				w.api.fault(status, c.status)
				request := w.submit(t, clientPod("player-0"))

				w.api.fault(status, 0)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				if got := condition(w.api.request(t, request)); got != c.want {
					t.Errorf("the request is %s, want %s", got, c.want)
				}
				if got := w.api.count(status); got != c.wantWrites {
					t.Errorf("the signer wrote the status %d times, want %d", got, c.wantWrites)
				}
			})
		})
	}
}

// After the eighth refused write the signer writes Failed, and the API
// server can refuse that write too. The signer then waits as after any
// other refused write, so a refusal that lasts several minutes costs one
// write each LongestRetry, and the request is issued when the API
// server accepts writes again.
func TestTheSignerWaitsWhenTheAPIServerRefusesTheWriteOfFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		status := "PUT /apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api/status"
		w.api.fault(status, http.StatusInternalServerError)
		request := w.submit(t, clientPod("player-0"))

		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got, most := w.api.count(status), 2*podcertificates.TriesToFail+2; got > most {
			t.Errorf("in ten minutes of refusals the signer wrote the status %d times, want at most %d", got, most)
		}
		w.api.fault(status, 0)
		time.Sleep(podcertificates.LongestRetry)
		synctest.Wait()
		w.issuedLeaf(t, w.api.request(t, request))
	})
}

// The signer does not write Failed on a request that the API server
// does not answer for, or on one that is gone, because Failed is final.
func TestTheSignerReadsTheRequestAgainBeforeItWritesFailed(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) { readsTheRequestAgain(t, status) })
	}
}

func readsTheRequestAgain(t *testing.T, status int) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Retry(errors.New("the ServiceAccount is not in the cache"))
		}
		w.start(t)
		request := w.submit(t, clientPod("player-0"))
		get := "/apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api"
		w.api.fault("GET "+get, status)

		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if got := condition(w.api.request(t, request)); got != "none" {
			t.Errorf("after the read of the request failed, the request is %s, want none", got)
		}
	})
}

// The API server deletes a request 15 minutes after its creation, so
// the signer drops the tries of a request that is gone. A new request
// of the same name starts again from its first try.
func TestTheSignerDropsTheTriesOfARequestThatIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Retry(errors.New("the ServiceAccount is not in the cache"))
		}
		w.start(t)
		request := w.submit(t, clientPod("player-0"))
		time.Sleep(time.Minute)
		synctest.Wait()
		w.api.deleteRequest(request)
		w.signer.Wake()
		synctest.Wait()

		again := w.submit(t, clientPod("player-0"))
		time.Sleep(podcertificates.FirstRetry)
		synctest.Wait()
		if got := condition(w.api.request(t, again)); got != "none" {
			t.Errorf("after two tries the new request is %s, want none, because the old request's tries were dropped", got)
		}
	})
}

// A pod from the operator's cache can be older than the pod that the API
// server serves, so the signer reads the pod again before it denies.
func TestTheSignerReadsACachedPodAgainBeforeItDenies(t *testing.T) {
	cases := []struct {
		name   string
		cached func(pod *corev1.Pod)
	}{
		{"a cached pod that is not bound yet", func(pod *corev1.Pod) { pod.Spec.NodeName = "" }},
		{"a cached earlier pod of the name", func(pod *corev1.Pod) { pod.UID = "earlier" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				pod := clientPod("player-0")
				cached := pod.DeepCopy()
				c.cached(cached)
				w.config.CachedPod = func(namespace, name string) (*corev1.Pod, bool) { return cached, name == pod.Name }
				w.start(t)

				w.issuedLeaf(t, w.submit(t, pod))
			})
		})
	}
}

// A refused read of the served pod, after a cached pod that the signer
// would deny, is tried again.
func TestARefusedReadAfterACachedPodIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		pod := clientPod("player-0")
		cached := pod.DeepCopy()
		cached.UID = "earlier"
		w.config.CachedPod = func(namespace, name string) (*corev1.Pod, bool) { return cached, true }
		w.start(t)
		w.api.fault("GET /api/v1/namespaces/media/pods/", http.StatusInternalServerError)
		request := w.submit(t, pod)

		w.api.fault("GET /api/v1/namespaces/media/pods/", 0)
		time.Sleep(podcertificates.FirstRetry)
		synctest.Wait()
		w.issuedLeaf(t, w.api.request(t, request))
	})
}

// The signer answers no request, and mints no CA, until its sources
// have synced, and it answers no request until the list of the requests
// has succeeded.
func TestTheSignerWaitsForItsSources(t *testing.T) {
	cases := []struct {
		name           string
		synced         bool
		requestsSynced bool
		wantSecret     bool
		want           string
	}{
		{"no source synced", false, false, false, "none"},
		{"the requests not listed", true, false, true, "none"},
		{"every source synced", true, true, true, "Issued Issued"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.config.Sources.Synced = func() bool { return c.synced }
				w.config.Sources.RequestsSynced = func() bool { return c.requestsSynced }
				w.start(t)
				request := w.submit(t, clientPod("player-0"))

				if got := w.api.secret(namespace, secretName) != nil; got != c.wantSecret {
					t.Errorf("the CA's Secret exists: %v, want %v", got, c.wantSecret)
				}
				if got := condition(request); got != c.want {
					t.Errorf("the request is %s, want %s", got, c.want)
				}
			})
		})
	}
}

// A request for another signer and a settled request are not answered.
func TestTheSignerAnswersOnlyItsOwnPendingRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("player-0")
		w.api.putPod(pod)
		other := podcertificatestest.Request(pod, "other.liken.sh/client")
		w.api.putRequest(other)
		w.signer.Wake()
		synctest.Wait()

		if got := condition(w.api.request(t, other)); got != "none" {
			t.Errorf("the request for another signer is %s, want none", got)
		}
	})
}

// A request whose CSR does not parse is tried again, and fails on the
// eighth try with the cause.
func TestARequestWithABrokenCSRFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("player-0")
		request := podcertificatestest.Request(pod, signerName)
		request.Spec.StubPKCS10Request = []byte("not a CSR")
		w.api.putPod(pod)
		w.api.putRequest(request)
		w.signer.Wake()
		time.Sleep(5 * time.Minute)
		synctest.Wait()

		stored := w.api.request(t, request)
		if got := condition(stored); got != "Failed SigningFailed" {
			t.Fatalf("the request is %s, want Failed SigningFailed", got)
		}
		if got := stored.Status.Conditions[0].Message; !strings.HasPrefix(got, "The signer tried 8 times: reading the request's CSR: ") {
			t.Errorf("the Failed message is %q, want the tries and the CSR's error", got)
		}
		if fmt.Sprint(w.refused) != "[player-0-api Failed SigningFailed pod player-0-uid]" {
			t.Errorf("the reports of refusals are %v, want the Failed request", w.refused)
		}
	})
}

// A read of the pod that the API server refuses is tried again.
func TestARefusedReadOfThePodIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.fault("GET /api/v1/namespaces/media/pods/", http.StatusInternalServerError)
		request := w.submit(t, clientPod("player-0"))
		if got := condition(request); got != "none" {
			t.Fatalf("after a refused read of the pod the request is %s, want none", got)
		}

		w.api.fault("GET /api/v1/namespaces/media/pods/", 0)
		time.Sleep(podcertificates.FirstRetry)
		synctest.Wait()
		w.issuedLeaf(t, w.api.request(t, request))
	})
}

// MayUse asks the API server whether the pod's ServiceAccount may use
// the signer.
func TestMayUseAsksTheAPIServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.permit("system:serviceaccount:media:player", signerName)
		cases := []struct {
			serviceAccount string
			want           bool
		}{{"player", true}, {"default", false}}
		for _, c := range cases {
			got, err := podcertificates.MayUse(t.Context(), w.client, signerName, "media", c.serviceAccount)
			if err != nil || got != c.want {
				t.Errorf("MayUse(%s) = %v, %v, want %v", c.serviceAccount, got, err, c.want)
			}
		}
		w.api.fault("POST /apis/authorization.k8s.io/", http.StatusInternalServerError)
		if _, err := podcertificates.MayUse(t.Context(), w.client, signerName, "media", "player"); err == nil {
			t.Errorf("MayUse answered no error while the API server refused the review")
		}
	})
}

// A transient refusal of the read before Failed does not start the
// tries again, so the signer writes Failed on the next try.
func TestARefusedReadBeforeFailedKeepsTheTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Retry(errors.New("the ServiceAccount is not in the cache"))
		}
		w.start(t)
		get := "GET /apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api"
		// The first seven tries read nothing; the eighth reads the request.
		w.api.faultAt(get, http.StatusInternalServerError, 1)
		request := w.submit(t, clientPod("player-0"))
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		if got := condition(w.api.request(t, request)); got != "none" {
			t.Fatalf("after the refused read the request is %s, want none", got)
		}

		time.Sleep(podcertificates.LongestRetry)
		synctest.Wait()
		if got := condition(w.api.request(t, request)); got != "Failed SigningFailed" {
			t.Errorf("one try after the refused read the request is %s, want Failed SigningFailed", got)
		}
	})
}

// A refused write of Denied is written again as Denied, and never turns
// into Failed with the refusal's message, even after as many refusals
// as a request has tries.
func TestARefusedDenialStaysADenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Deny("NotPermitted", "The ServiceAccount may not use the signer")
		}
		w.start(t)
		status := "PUT /apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api/status"
		w.api.faultFirst(status, http.StatusConflict, podcertificates.TriesToFail)
		request := w.submit(t, clientPod("player-0"))
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := condition(w.api.request(t, request)); got != "Denied NotPermitted" {
			t.Errorf("after ten minutes of refused writes the request is %s, want Denied NotPermitted", got)
		}
	})
}

// The signer answers a pod with no ServiceAccount as default, as the
// API server does, names a leaf with no URI SAN by its common name, and
// leaves a settled request as it is.
func TestTheSignerNamesWhatTheLeafHas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			return podcertificates.Issue(podcertificates.Leaf{CommonName: "player"})
		}
		w.start(t)
		pod := podcertificatestest.Pod("media", "player-0", "", signerName)
		request := podcertificatestest.Request(pod, signerName)
		request.Spec.ServiceAccountName = "default"
		w.api.putPod(pod)
		w.api.putRequest(request)
		w.signer.Wake()
		synctest.Wait()

		stored := w.api.request(t, request)
		if got := stored.Status.Conditions; len(got) != 1 || got[0].Message != "Signed for player" {
			t.Fatalf("the request has the conditions %+v, want Issued with the message Signed for player", got)
		}
		w.signer.Wake()
		synctest.Wait()
		if got := w.api.count("PUT /apis/certificates.k8s.io/v1/namespaces/media/podcertificaterequests/player-0-api/status"); got != 1 {
			t.Errorf("the signer wrote the settled request's status %d times, want 1", got)
		}
	})
}

// A wake before a retry is due does not try the request early.
func TestAWakeDoesNotTryARequestEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Decide = func(context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
			w.mutex.Lock()
			w.decisions++
			w.mutex.Unlock()
			return podcertificates.Retry(errors.New("the ServiceAccount is not in the cache"))
		}
		w.start(t)
		w.submit(t, clientPod("player-0"))
		w.signer.Wake()
		synctest.Wait()
		if w.decisions != 1 {
			t.Errorf("after a wake inside the wait the signer decided %d times, want 1", w.decisions)
		}
	})
}
