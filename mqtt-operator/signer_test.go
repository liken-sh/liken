package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// clientPod is a pod on node-1 that runs as the ServiceAccount and
// projects a certificate of the signer.
func clientPod(namespace, name, serviceAccount string) corev1.Pod {
	return corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: types.UID("uid-" + name)},
		Spec: corev1.PodSpec{
			NodeName: "node-1", ServiceAccountName: serviceAccount,
			Volumes: []corev1.Volume{{Name: "certificate", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{PodCertificate: &corev1.PodCertificateProjection{SignerName: signerName, KeyType: "ECDSAP384"}}},
			}}}},
		},
	}
}

// requestFor is the request the kubelet of node-1 sends for the pod.
func requestFor(t *testing.T, pod corev1.Pod) certificatesv1.PodCertificateRequest {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("making the pod's key: %v", err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatalf("making the stub CSR: %v", err)
	}
	return certificatesv1.PodCertificateRequest{
		TypeMeta:   metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "PodCertificateRequest"},
		ObjectMeta: metav1.ObjectMeta{Name: "request-" + pod.Name, Namespace: pod.Namespace},
		Spec: certificatesv1.PodCertificateRequestSpec{
			SignerName: signerName, PodName: pod.Name, PodUID: pod.UID,
			ServiceAccountName: pod.Spec.ServiceAccountName, NodeName: "node-1",
			MaxExpirationSeconds: new(int32(86400)), StubPKCS10Request: csr,
		},
	}
}

// signedRequest stores the pod and its request, and answers the request
// once the operator is idle.
func signedRequest(t *testing.T, w *world, pod corev1.Pod, request certificatesv1.PodCertificateRequest) certificatesv1.PodCertificateRequest {
	t.Helper()
	w.api.put(podsStore, pod)
	w.api.put(requestsStore, request)
	w.waitForIdle()
	var out certificatesv1.PodCertificateRequest
	w.api.stored(t, requestsStore, request.Namespace, request.Name, &out)
	return out
}

func conditionOfRequest(request certificatesv1.PodCertificateRequest) metav1.Condition {
	if len(request.Status.Conditions) == 0 {
		return metav1.Condition{}
	}
	return request.Status.Conditions[0]
}

// issuedCertificate parses the certificate of an issued request, and
// checks it against the CAs of the signer's bundles.
func issuedCertificate(t *testing.T, w *world, request certificatesv1.PodCertificateRequest) *x509.Certificate {
	t.Helper()
	if c := conditionOfRequest(request); c.Type != certificatesv1.PodCertificateRequestConditionTypeIssued {
		t.Fatalf("the request has the condition %+v, want Issued", c)
	}
	block, _ := pem.Decode([]byte(request.Status.CertificateChain))
	if block == nil {
		t.Fatalf("the certificate chain %q has no PEM block", request.Status.CertificateChain)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parsing the certificate: %v", err)
	}
	roots := x509.NewCertPool()
	for _, bundle := range w.api.all(bundlesStore) {
		roots.AppendCertsFromPEM([]byte(bundle["spec"].(map[string]any)["trustBundle"].(string)))
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("the certificate does not verify against the published bundles: %v", err)
	}
	return cert
}

func TestTheSignerIssuesACertificateThatNamesThePodsServiceAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("media", "player-0", "player")
		request := signedRequest(t, w, pod, requestFor(t, pod))

		cert := issuedCertificate(t, w, request)
		if len(cert.URIs) != 1 || cert.URIs[0].String() != "spiffe://mqtt.liken.sh/ns/media/sa/player" {
			t.Errorf("the certificate's URIs are %v, want spiffe://mqtt.liken.sh/ns/media/sa/player", cert.URIs)
		}
		if cert.Subject.CommonName != "system:serviceaccount:media:player" {
			t.Errorf("the certificate's common name is %q, want system:serviceaccount:media:player", cert.Subject.CommonName)
		}
		if len(cert.DNSNames) != 0 || slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
			t.Errorf("a client's certificate has the DNS names %v and the usages %v, want none and client only", cert.DNSNames, cert.ExtKeyUsage)
		}
		if got := cert.NotAfter.Sub(cert.NotBefore); got != 24*time.Hour {
			t.Errorf("the certificate lasts %s, want the 24h the request allows", got)
		}
	})
}

func TestTheSignerDeniesAServiceAccountThatMayNotUseIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.allowed = func(user, namespace string) bool { return user != "system:serviceaccount:media:stranger" }
		pod := clientPod("media", "stranger-0", "stranger")
		request := signedRequest(t, w, pod, requestFor(t, pod))

		if c := conditionOfRequest(request); c.Type != certificatesv1.PodCertificateRequestConditionTypeDenied || c.Reason != denyNotPermitted {
			t.Errorf("the request has the condition %+v, want Denied %s", c, denyNotPermitted)
		}
		if request.Status.CertificateChain != "" {
			t.Errorf("the denied request has a certificate")
		}
		// The message is the text that kubectl describe shows, so it is
		// checked whole.
		want := "The certificate request request-stranger-0 for the signer mqtt.liken.sh/client: NotPermitted: " +
			"The ServiceAccount media/stranger may not use the signer mqtt.liken.sh/client. Bind it to the ClusterRole mqtt-client"
		if got := w.api.recorded.About("Pod", "stranger-0"); len(got) != 1 || got[0].Reason != "MQTTCertificateDenied" || got[0].Message != want {
			t.Errorf("the pod's Events are %+v, want one MQTTCertificateDenied with the message %q", got, want)
		}
	})
}

// Each denial posts an Event on the pod that the request names, except
// WrongNode, which another node's kubelet sent, and a pod that does not
// exist.
func TestTheSignerDeniesARequestThatDoesNotMatchThePod(t *testing.T) {
	cases := []struct {
		name   string
		change func(*corev1.Pod, *certificatesv1.PodCertificateRequest)
		reason string
		events int
	}{
		{"a later pod of the same name", func(p *corev1.Pod, _ *certificatesv1.PodCertificateRequest) { p.UID = "uid-a-later-pod" }, podcertificates.DenyPodGone, 0},
		{"a pod that does not exist", func(_ *corev1.Pod, r *certificatesv1.PodCertificateRequest) { r.Spec.PodName = "player-1" }, podcertificates.DenyPodGone, 0},
		{"a pod that is being deleted", func(p *corev1.Pod, _ *certificatesv1.PodCertificateRequest) {
			p.DeletionTimestamp = &metav1.Time{Time: time.Now()}
		}, podcertificates.DenyPodGone, 1},
		{"another node", func(_ *corev1.Pod, r *certificatesv1.PodCertificateRequest) { r.Spec.NodeName = "node-2" }, podcertificates.DenyWrongNode, 0},
		{"another ServiceAccount", func(_ *corev1.Pod, r *certificatesv1.PodCertificateRequest) {
			r.Spec.ServiceAccountName = "bus"
		}, podcertificates.DenyWrongServiceAccount, 1},
		{"a pod with no certificate volume", func(p *corev1.Pod, _ *certificatesv1.PodCertificateRequest) { p.Spec.Volumes = nil }, podcertificates.DenyNoProjection, 1},
		{"a pod with the certificate of another signer", func(p *corev1.Pod, _ *certificatesv1.PodCertificateRequest) {
			p.Spec.Volumes[0].Projected.Sources[0].PodCertificate.SignerName = "example.com/other"
		}, podcertificates.DenyNoProjection, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				pod := clientPod("media", "player-0", "player")
				request := requestFor(t, pod)
				c.change(&pod, &request)
				request = signedRequest(t, w, pod, request)
				if got := conditionOfRequest(request); got.Type != certificatesv1.PodCertificateRequestConditionTypeDenied || got.Reason != c.reason {
					t.Errorf("the request has the condition %+v, want Denied %s", got, c.reason)
				}
				if got := w.api.recorded.About("Pod", "player-0"); len(got) != c.events {
					t.Errorf("the pod's Events are %+v, want %d MQTTCertificateDenied", got, c.events)
				}
			})
		})
	}
}

// The API server runs a pod with no serviceAccountName as the
// ServiceAccount default, and the kubelet's request names default.
func TestAPodWithNoServiceAccountNameGetsTheCertificateOfDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("media", "player-0", "")
		request := requestFor(t, pod)
		request.Spec.ServiceAccountName = "default"
		cert := issuedCertificate(t, w, signedRequest(t, w, pod, request))
		if cert.Subject.CommonName != "system:serviceaccount:media:default" {
			t.Errorf("the certificate's common name is %q, want system:serviceaccount:media:default", cert.Subject.CommonName)
		}
	})
}

// A request that the signer cannot answer, because the API server
// refuses each SubjectAccessReview, stays pending through 8 tries, and
// then fails. The backoff from podcertificates.FirstRetry doubles, so
// the eighth try is about two minutes after the first.
func TestTheSignerFailsARequestAfterEightTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.refuse("POST", "authorization.k8s.io/v1/subjectaccessreviews", 500)
		pod := clientPod("media", "player-0", "player")
		request := signedRequest(t, w, pod, requestFor(t, pod))
		if len(request.Status.Conditions) != 0 {
			t.Fatalf("after the first try the request has the conditions %+v, want none", request.Status.Conditions)
		}

		time.Sleep(5 * time.Minute)
		synctest.Wait()
		w.api.stored(t, requestsStore, request.Namespace, request.Name, &request)
		if got := conditionOfRequest(request); got.Type != certificatesv1.PodCertificateRequestConditionTypeFailed || got.Reason != podcertificates.FailSigningFailed {
			t.Errorf("the request has the condition %+v, want Failed %s", got, podcertificates.FailSigningFailed)
		}
		if got := w.api.recorded.About("Pod", "player-0"); len(got) != 1 || got[0].Reason != "MQTTCertificateFailed" {
			t.Errorf("the pod's Events are %+v, want one MQTTCertificateFailed", got)
		}
	})
}

func TestTheSignerWaitsForAPodThatIsNotOnANode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		pod := clientPod("media", "player-0", "player")
		request := requestFor(t, pod)
		pod.Spec.NodeName = ""
		if got := signedRequest(t, w, pod, request); len(got.Status.Conditions) != 0 {
			t.Errorf("the request has the conditions %+v, want none while the pod is not bound", got.Status.Conditions)
		}
	})
}

func TestABrokerPodGetsTheNamesOfItsService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		pod := clientPod("media", "bus-0", "bus")
		pod.Labels = map[string]string{brokerLabel: "bus"}
		cert := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))

		if !slices.Contains(cert.DNSNames, "bus.media.svc") || !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
			t.Errorf("the broker's certificate has the DNS names %v and the usages %v, want bus.media.svc and the server usage",
				cert.DNSNames, cert.ExtKeyUsage)
		}
	})
}

func TestAPodWithTheBrokerLabelAndAnotherServiceAccountGetsNoServerNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		pod := clientPod("media", "impostor-0", "player")
		pod.Labels = map[string]string{brokerLabel: "bus"}
		cert := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))

		if len(cert.DNSNames) != 0 {
			t.Errorf("a pod that runs as player has the DNS names %v, want none", cert.DNSNames)
		}
	})
}

func TestTheOperatorMintsOneCAAndPublishesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		var secret corev1.Secret
		if !w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret) {
			t.Fatalf("the operator wrote no Secret %s", caSecretName)
		}
		bundles := w.api.all(bundlesStore)
		if len(bundles) != 1 {
			t.Fatalf("the operator published %d bundles, want 1", len(bundles))
		}
		if got := keyTypeOf(issuingCA(t, w)); got != podcertificates.ECDSAP384 {
			t.Errorf("the CA's key type is %s, want %s", got, podcertificates.ECDSAP384)
		}
		// A second copy of the operator reads the same CA.
		w.stop()
		w.start(t)
		if got := len(w.api.all(bundlesStore)); got != 1 {
			t.Errorf("after a restart the operator published %d bundles, want 1", got)
		}
	})
}

func TestAPodOfAServiceAccountThatTheOperatorDidNotCreateGetsNoServerNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.put(serviceAccountsStore, corev1.ServiceAccount{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "media"}})
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		pod := clientPod("media", "bus-0", "bus")
		pod.Labels = map[string]string{brokerLabel: "bus"}
		cert := issuedCertificate(t, w, signedRequest(t, w, pod, requestFor(t, pod)))

		if len(cert.DNSNames) != 0 {
			t.Errorf("a pod of a ServiceAccount bus that the operator did not create has the DNS names %v, want none", cert.DNSNames)
		}
	})
}
