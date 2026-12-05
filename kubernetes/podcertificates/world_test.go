package podcertificates_test

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// The names of the test's signer. The annotation prefix is
// library-operator's, so the tests read state under a prefix that is
// not the plain ca-.
const (
	signerName       = "test.liken.sh/api"
	namespace        = "liken-system"
	secretName       = "test-api-ca"
	annotationPrefix = "library.liken.sh/gossip-ca-"
	compromised      = "test.liken.sh/compromised"
	bundleLabel      = "test.liken.sh/api-ca"
)

// world is a signer that runs against the fake API server.
type world struct {
	api       *fakeAPI
	events    *eventstest.Events
	client    *apiclient.Client
	recorder  *events.Recorder
	config    podcertificates.Config
	signer    *podcertificates.Signer
	cancel    context.CancelFunc
	done      chan struct{}
	decisions int
	// beforeRun, when it is set, runs after New and before Run.
	beforeRun func()

	mutex   sync.Mutex
	issued  []string
	refused []string
	steps   []string
}

// newWorld builds the world's configuration, which a test can change
// before start.
func newWorld(t *testing.T) *world { return newWorldOn(t, newFakeAPI()) }

// newWorldOn builds a world on the objects of another world's API
// server, as an operator that restarted.
func newWorldOn(t *testing.T, api *fakeAPI) *world {
	w := &world{api: api, events: &eventstest.Events{}}
	server := apiservertest.Start(t, w.events.Around(w.api))
	w.client = apiclient.New(apiservertest.Host, server.Client(), "")
	w.recorder = events.New(t.Context(), w.client, "test-operator", events.Options{})
	w.config = podcertificates.Config{
		Client: w.client, Recorder: w.recorder, Component: "test-operator",
		SignerName: signerName, Namespace: namespace, SecretName: secretName, CASubject: "test.liken.sh API CA",
		BundleLabel: bundleLabel, BundleLabelValue: "true", AnnotationPrefix: annotationPrefix,
		CompromiseAnnotation: compromised, CAReasonPrefix: "Test", CertificateReasonPrefix: "TestAPI",
		Settings: podcertificates.DefaultSettings(),
		Sources: podcertificates.Sources{
			Requests:       w.api.requestList,
			Bundles:        w.api.bundleList,
			Synced:         func() bool { return true },
			RequestsSynced: func() bool { return true },
		},
		Decide: func(_ context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) podcertificates.Decision {
			w.mutex.Lock()
			w.decisions++
			w.mutex.Unlock()
			return podcertificates.Issue(podcertificates.ServiceAccountLeaf("test.liken.sh", pod.Namespace, pod.Spec.ServiceAccountName))
		},
		Reports: podcertificates.Reports{
			Issued: func(request *certificatesv1.PodCertificateRequest, _ *corev1.Pod, _ podcertificates.Issued) {
				w.record(&w.issued, request.Name)
			},
			Refused: func(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, conditionType, reason, _ string) {
				refusedPod := "no pod"
				if pod != nil {
					refusedPod = "pod " + string(pod.UID)
				}
				w.record(&w.refused, request.Name+" "+conditionType+" "+reason+" "+refusedPod)
			},
			CA: func(_ *podcertificates.CA, step string) { w.record(&w.steps, step) },
		},
	}
	return w
}

func (w *world) record(into *[]string, value string) {
	w.mutex.Lock()
	*into = append(*into, value)
	w.mutex.Unlock()
}

// start runs the signer until stop or the end of the test.
func (w *world) start(t *testing.T) *world {
	w.signer = podcertificates.New(w.config)
	w.api.mutex.Lock()
	w.api.bundlesChanged = w.signer.Wake
	w.api.mutex.Unlock()
	if w.beforeRun != nil {
		w.beforeRun()
	}
	ctx, cancel := context.WithCancel(t.Context())
	w.cancel, w.done = cancel, make(chan struct{})
	go func() {
		defer close(w.done)
		w.signer.Run(ctx)
	}()
	t.Cleanup(w.stop)
	synctest.Wait()
	return w
}

// stop ends the signer and waits for its goroutine, as a restart of the
// operator does.
func (w *world) stop() {
	w.cancel()
	<-w.done
}

// startWorld starts a signer with the default configuration.
func startWorld(t *testing.T) *world { return newWorld(t).start(t) }

// submit stores the pod and the kubelet's request for it, wakes the
// signer, and answers the request after the signer has handled it.
func (w *world) submit(t *testing.T, pod *corev1.Pod) *certificatesv1.PodCertificateRequest {
	request := podcertificatestest.Request(pod, signerName)
	if pod.Name != "" {
		w.api.putPod(pod)
	}
	w.api.putRequest(request)
	w.signer.Wake()
	synctest.Wait()
	return w.api.request(t, request)
}

func clientPod(name string) *corev1.Pod {
	return podcertificatestest.Pod("media", name, "player", signerName)
}

// condition is the type and reason of the request's final condition,
// or none.
func condition(request *certificatesv1.PodCertificateRequest) string {
	if len(request.Status.Conditions) == 0 {
		return "none"
	}
	return request.Status.Conditions[0].Type + " " + request.Status.Conditions[0].Reason
}

// issuedLeaf parses the leaf of an issued request, and checks it
// against the signer's bundles.
func (w *world) issuedLeaf(t *testing.T, request *certificatesv1.PodCertificateRequest) *x509.Certificate {
	t.Helper()
	if condition(request) != "Issued Issued" {
		t.Fatalf("the request is %s, want Issued", condition(request))
	}
	block := []byte(request.Status.CertificateChain)
	certs, err := parseCertificates(block)
	if err != nil || len(certs) != 1 {
		t.Fatalf("the status has %d certificates (%v), want the leaf alone", len(certs), err)
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{Roots: w.bundlePool(t), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		CurrentTime: certs[0].NotBefore.Add(time.Minute)}); err != nil {
		t.Errorf("the leaf does not verify against the signer's bundles: %v", err)
	}
	return certs[0]
}

func (w *world) bundlePool(t *testing.T) *x509.CertPool {
	pool := x509.NewCertPool()
	for _, bundle := range w.api.bundleList() {
		if bundle.Spec.SignerName != signerName || bundle.Labels[bundleLabel] != "true" {
			t.Errorf("the bundle %s has the signer %q and the labels %v, want %s and %s=true",
				bundle.Name, bundle.Spec.SignerName, bundle.Labels, signerName, bundleLabel)
		}
		pool.AppendCertsFromPEM([]byte(bundle.Spec.TrustBundle))
	}
	return pool
}

func parseCertificates(text []byte) ([]*x509.Certificate, error) {
	var ders []byte
	for {
		block, rest := pem.Decode(text)
		if block == nil {
			return x509.ParseCertificates(ders)
		}
		ders = append(ders, block.Bytes...)
		text = rest
	}
}

// reasons are the reasons of the Events about an object.
func (w *world) reasons(kind, name string) string {
	var reasons []string
	for _, event := range w.events.About(kind, name) {
		reasons = append(reasons, event.Reason)
	}
	return strings.Join(reasons, " ")
}
