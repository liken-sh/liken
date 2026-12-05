package main

// A broker's own pod gets a certificate with the DNS names of the
// broker's Service. The signer decides the names from the watches of
// the Brokers and of the ServiceAccounts, and the kubelet keeps a
// certificate until its beginRefreshAt, two thirds of its life. So a
// certificate issued while a watch lags or is down would leave the
// broker's clients unable to check its name for days.

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// brokerPod is the pod of the managed Broker bus in media, as its
// StatefulSet makes it.
func brokerPod() corev1.Pod {
	pod := clientPod("media", "bus-0", "bus")
	pod.Labels = map[string]string{brokerLabel: "bus"}
	return pod
}

// reread answers the request as the API server stores it now.
func reread(t *testing.T, w *world, request certificatesv1.PodCertificateRequest) certificatesv1.PodCertificateRequest {
	t.Helper()
	var out certificatesv1.PodCertificateRequest
	w.api.stored(t, requestsStore, request.Namespace, request.Name, &out)
	return out
}

// The watch of ServiceAccounts can be down, such as after a refused
// watch while the API server restarts. The signer reads the broker's
// ServiceAccount from the API server, so the broker's pod still gets
// the names.
func TestABrokerPodGetsTheNamesOfItsServiceWhileTheServiceAccountWatchIsDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		w.stop()
		w.api.refuseWatches(serviceAccountsStore, http.StatusServiceUnavailable)
		w.start(t)

		pod := brokerPod()
		cert := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))
		if want := "bus.media.svc"; !slices.Contains(cert.DNSNames, want) {
			t.Errorf("while the API server refuses the watch of ServiceAccounts, the broker's certificate has the DNS names %v, want %s among them", cert.DNSNames, want)
		}
	})
}

// The request of the broker's pod can arrive before its ServiceAccount
// exists, such as after a person deleted it and before the operator
// created it again. The signer tries the request again, and signs it
// with the names once the ServiceAccount exists.
func TestABrokerPodWaitsForItsServiceAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse(http.MethodPost, serviceAccountsStore, http.StatusServiceUnavailable)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()

		pod := brokerPod()
		request := signedRequest(t, w, pod, requestFor(t, pod))
		if c := conditionOfRequest(request); c.Type != "" {
			t.Fatalf("while the ServiceAccount bus does not exist, the broker's request has the condition %+v, want it pending", c)
		}

		w.api.refuse(http.MethodPost, serviceAccountsStore, 0)
		time.Sleep(podcertificates.LongestRetry)
		w.waitForIdle()
		cert := issuedCertificate(t, w, reread(t, w, request))
		if want := "bus.media.svc"; !slices.Contains(cert.DNSNames, want) {
			t.Errorf("after the operator created the ServiceAccount bus, the broker's certificate has the DNS names %v, want %s among them", cert.DNSNames, want)
		}
	})
}
