// Package podcertificates is a signer for PodCertificateRequests, and
// the CA that it signs from.
//
// The kubelet of a pod with a podCertificate projection makes the pod's
// key and sends a PodCertificateRequest for the projection's signer
// name. The request names the pod, its UID, its node, and its
// ServiceAccount, and does not record who created it. So each operator
// installs a ValidatingAdmissionPolicy that allows a request for its
// signer only from the kubelet of the node that the request names, and
// the signer checks the request against the pod that the API server
// serves.
//
// An operator uses the package in these steps:
//
//  1. It fills a Config with its names, its Settings, and its functions:
//     Decide for the leaf of each request, and the optional reports,
//     CachedPod, and Compromised.
//  2. It calls New, and then either Signer.Watch, which starts the
//     watches of the requests, the bundles, and the CA's Secret, or
//     sets Config.Sources to watches of its own, which call
//     Signer.Wake on each change.
//  3. It calls Signer.Run in the leader of its election Lease only,
//     with a client whose write guard is the Lease, because two signers
//     would race on the CA's Secret and on each request's one status
//     write.
//
// A pod of the operator itself cannot project its own signer, so it
// signs its own leaf in memory with Authority.Identity, from
// Signer.Authority in the leader or from ReadAuthority in any replica.
//
// Denied and Failed are final, because the API server allows one status
// write and the kubelet does not ask again. So the signer denies only a
// request whose pod the API server answered for, and writes Failed only
// after it reads the request again and finds it still pending.
package podcertificates

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// Config is what an operator gives the signer.
type Config struct {
	Client   *apiclient.Client
	Recorder *events.Recorder
	// Log receives a line for each retry and each failed step. Nil
	// writes nothing. Each line starts with Component.
	Log       io.Writer
	Component string

	// SignerName is the name that each projection and each request
	// names, such as mqtt.liken.sh/client.
	SignerName string
	// Namespace and SecretName name the CA's Secret.
	Namespace, SecretName string
	// CASubject starts the common name of each CA, which ends with the
	// CA's serial, such as "mqtt.liken.sh client CA".
	CASubject string
	// BundleLabel and BundleLabelValue are the label of each
	// ClusterTrustBundle of the signer, which each trust projection
	// selects on.
	BundleLabel, BundleLabelValue string
	// AnnotationPrefix starts each annotation that records the CA's
	// state on its Secret, such as mqtt.liken.sh/ca-.
	AnnotationPrefix string
	// CompromiseAnnotation is the annotation that a person sets on the
	// Secret when the CA's key is compromised.
	CompromiseAnnotation string
	// CAReasonPrefix starts the reason of each Event on the Secret, and
	// CertificateReasonPrefix the reason of each Event on a pod, so that
	// each operator keeps the reasons it posts.
	CAReasonPrefix, CertificateReasonPrefix string

	Settings Settings

	// Sources are the operator's own watches. Signer.Watch sets them.
	Sources Sources
	// CachedPod, when it is not nil, answers a pod from the operator's
	// watches. The signer reads a pod that it does not answer from the
	// API server, and reads a cached pod again from the API server
	// before it denies a request, because a cache can be behind.
	CachedPod func(namespace, name string) (*corev1.Pod, bool)
	// Decide answers the leaf of a request whose pod passed the checks
	// that every signer makes.
	Decide func(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) Decision
	// Reports, when set, run after what they name.
	Reports Reports
	// Compromised, when it is not nil, runs after a compromise, once the
	// bundles contain only the new CA. started is when the procedure
	// started: each pod created before it can have a leaf from the
	// compromised CA. It answers a sentence that the CACompromiseHandled
	// Event adds, such as how many pods it deleted. An error makes the
	// signer try the procedure again.
	Compromised func(ctx context.Context, secret events.ObjectReference, started time.Time) (string, error)
}

// Sources are the reads of the operator's watches.
type Sources struct {
	// Requests answers the requests of every signer, or of this one.
	Requests func() []certificatesv1.PodCertificateRequest
	// Bundles answers the ClusterTrustBundles of every signer, or of
	// this one.
	Bundles func() []certificatesv1.ClusterTrustBundle
	// Synced reports whether the watches of the bundles and the Secret,
	// and any watch that CachedPod reads, have read their collections.
	// The signer does nothing before.
	Synced func() bool
	// RequestsSynced reports whether the list of the requests has
	// succeeded. The signer runs the CA before, and answers no request.
	RequestsSynced func() bool
}

// Reports are functions that the signer calls, so that the operator can
// record what happened in its own metrics, conditions, and pods. A nil
// function is not called.
type Reports struct {
	// Issued runs after the signer writes a leaf into a request.
	Issued func(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, leaf Issued)
	// Refused runs after the signer writes Denied or Failed. pod is nil
	// when the pod does not exist, and when the pod of the request's name
	// has another uid. That pod replaced the one that sent the request,
	// and the refusal is not about it.
	Refused func(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, conditionType, reason, message string)
	// RequestsListed runs when the list of the requests first succeeds,
	// and RequestsUnserved when the API server answers that it does not
	// serve the kind, or forbids the list. Only Signer.Watch calls them.
	RequestsListed, RequestsUnserved func()
	// CA runs after each round that read the CA, with the CA that signs
	// and the step of its rotation.
	CA func(issuing *CA, step string)
}

// Decision is the answer of Config.Decide: Issue, Deny, or Retry.
type Decision struct {
	leaf    *Leaf
	reason  string
	message string
	retry   error
}

// Issue answers a request with a leaf.
func Issue(leaf Leaf) Decision { return Decision{leaf: &leaf} }

// Deny refuses a request for good, with a reason in UpperCamelCase and
// a message.
func Deny(reason, message string) Decision { return Decision{reason: reason, message: message} }

// Retry answers a request later, for a fact that the operator could not
// read. After the eighth try the signer writes Failed with the error.
func Retry(err error) Decision { return Decision{retry: err} }

// The reasons of the denials that every signer makes.
const (
	DenyPodGone             = "PodGone"
	DenyWrongNode           = "WrongNode"
	DenyWrongServiceAccount = "WrongServiceAccount"
	DenyNoProjection        = "NoProjection"
	FailSigningFailed       = "SigningFailed"
)

// The reasons of the Events on a pod, after the operator's prefix.
const (
	reasonCertificateDenied = "CertificateDenied"
	reasonCertificateFailed = "CertificateFailed"
)

// How long the signer waits before it tries a request again, at first
// and at most, and how many tries a request takes before the signer
// writes Failed. The API server deletes a request 15 minutes after its
// creation, so the tries end well before that.
const (
	FirstRetry   = time.Second
	LongestRetry = 2 * time.Minute
	TriesToFail  = 8
)

// CARetryWait is how long the signer waits before it reads the CA's
// Secret again after a read or a write of the CA failed.
const CARetryWait = 30 * time.Second

// Signer is the CA and the signer of one signer name.
type Signer struct {
	config Config
	log    io.Writer
	// passes logs a step of the CA that fails.
	passes *failurelog.Log
	wake   chan struct{}

	mutex     sync.Mutex
	retries   map[string]retry
	authority *Authority
}

// retry is the wait of one request that the signer tries again.
type retry struct {
	tries int
	at    time.Time
}

// New builds a signer. It starts nothing.
func New(config Config) *Signer {
	log := config.Log
	if log == nil {
		log = io.Discard
	}
	return &Signer{config: config, log: log,
		passes: failurelog.Lines(fmt.Sprintf("%s: the signer %s", config.Component, config.SignerName), failurelog.To(log)),
		wake:   make(chan struct{}, 1), retries: map[string]retry{}}
}

// Wake makes the signer run a round soon. Each watch that the signer
// reads calls it on each change.
func (s *Signer) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Authority answers the CA that the last round signed from, and every CA
// of the bundles.
func (s *Signer) Authority() (*Authority, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.authority == nil {
		return nil, ErrNoCA
	}
	return s.authority, nil
}

// Run answers each wake until ctx ends. The watches wake it on every
// change, so it sets a timer only for a time that a round names: the
// deadline of a rotation step, the renewal of the CA, or the wait before
// a retry.
func (s *Signer) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		next := s.round(ctx, time.Now())
		var due <-chan time.Time
		timer.Stop()
		if !next.IsZero() {
			timer.Reset(max(time.Until(next), 0))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-due:
		}
	}
}

// round brings the CA one step on and answers every pending request. It
// returns the next time something is due, or zero.
func (s *Signer) round(ctx context.Context, now time.Time) time.Time {
	sources := s.config.Sources
	if !sources.Synced() {
		return time.Time{}
	}
	state, caOK, retry := s.reconcileCA(ctx, now)
	if caOK && !retry {
		s.passes.Worked()
	}
	next := time.Time{}
	if caOK {
		next = nextCAWake(state, s.config.Settings)
		// A step that is due and did not happen waits for its bundle to
		// reach the watch, whose event wakes the signer. A timer for it
		// would fire at once, again and again.
		if !next.After(now) {
			next = time.Time{}
		}
	}
	if retry && (next.IsZero() || now.Add(CARetryWait).Before(next)) {
		next = now.Add(CARetryWait)
	}
	if !caOK || state.issuing == nil || !sources.RequestsSynced() {
		return next
	}
	authority := &Authority{Issuing: state.issuing, Trusted: state.trusted()}
	pending := map[string]bool{}
	for _, request := range sources.Requests() {
		if request.Spec.SignerName != s.config.SignerName || settled(&request) {
			continue
		}
		pending[requestKey(&request)] = true
		if due := s.handle(ctx, &request, authority, now); !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	// The API server deletes a request 15 minutes after its creation, so
	// the wait of a request that is gone is dropped.
	s.mutex.Lock()
	for key := range s.retries {
		if !pending[key] {
			delete(s.retries, key)
		}
	}
	s.mutex.Unlock()
	return next
}

func requestKey(request *certificatesv1.PodCertificateRequest) string {
	return request.Namespace + "/" + request.Name
}

// settled reports whether the request has its final condition.
func settled(request *certificatesv1.PodCertificateRequest) bool {
	for _, condition := range request.Status.Conditions {
		switch condition.Type {
		case certificatesv1.PodCertificateRequestConditionTypeIssued,
			certificatesv1.PodCertificateRequestConditionTypeDenied,
			certificatesv1.PodCertificateRequestConditionTypeFailed:
			return true
		}
	}
	return false
}

// handle answers one pending request, and returns when to try it again,
// or zero.
func (s *Signer) handle(ctx context.Context, request *certificatesv1.PodCertificateRequest, authority *Authority, now time.Time) time.Time {
	s.mutex.Lock()
	waiting, retrying := s.retries[requestKey(request)]
	s.mutex.Unlock()
	if retrying && now.Before(waiting.at) {
		return waiting.at
	}
	pod, served, err := s.readPod(ctx, request, false)
	if err != nil {
		return s.tryAgain(ctx, request, now, fmt.Errorf("reading the pod: %w", err))
	}
	decision, wait := s.decide(ctx, request, pod)
	if decision.leaf == nil && decision.retry == nil && !served {
		// A cache can have an older pod than the API server: one that is
		// not bound yet, or an earlier pod of the same name. A denial is
		// final, so the signer decides it on the pod that the API server
		// answers now.
		if pod, _, err = s.readPod(ctx, request, true); err != nil {
			return s.tryAgain(ctx, request, now, fmt.Errorf("reading the pod: %w", err))
		}
		decision, wait = s.decide(ctx, request, pod)
	}
	switch {
	case wait:
		s.forget(request)
		return time.Time{}
	case decision.retry != nil:
		return s.tryAgain(ctx, request, now, decision.retry)
	case decision.leaf == nil:
		return s.deny(ctx, request, pod, decision.reason, decision.message, now)
	}
	return s.issue(ctx, request, pod, *decision.leaf, authority, now)
}

// readPod answers the pod from the cache, unless fromServer is set or
// the cache does not have it, and from the API server otherwise. A pod
// that the API server answers as absent is nil. served reports whether
// the API server answered.
func (s *Signer) readPod(ctx context.Context, request *certificatesv1.PodCertificateRequest, fromServer bool) (*corev1.Pod, bool, error) {
	if !fromServer && s.config.CachedPod != nil {
		if pod, found := s.config.CachedPod(request.Namespace, request.Spec.PodName); found {
			return pod, false, nil
		}
	}
	pod, err := apiclient.Get[corev1.Pod](s.config.Client.WithContext(ctx),
		"/api/v1/namespaces/"+request.Namespace+"/pods/"+request.Spec.PodName)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, true, nil
	}
	return pod, true, err
}

// decide makes the checks that every signer makes, and then asks the
// operator. wait is true when the pod is not bound to a node yet. The
// kubelet sends a request only for a pod on its node, so such a request
// stays pending.
func (s *Signer) decide(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) (Decision, bool) {
	if pod == nil || pod.UID != request.Spec.PodUID || pod.DeletionTimestamp != nil {
		return Deny(DenyPodGone, fmt.Sprintf("The pod %s with uid %s does not exist or is being deleted",
			request.Spec.PodName, request.Spec.PodUID)), false
	}
	if pod.Spec.NodeName == "" {
		return Decision{}, true
	}
	if pod.Spec.NodeName != string(request.Spec.NodeName) {
		return Deny(DenyWrongNode, fmt.Sprintf("The pod runs on node %q, and the request names node %q",
			pod.Spec.NodeName, request.Spec.NodeName)), false
	}
	if podServiceAccount(pod) != request.Spec.ServiceAccountName {
		return Deny(DenyWrongServiceAccount, fmt.Sprintf("The pod runs as the ServiceAccount %q, and the request names %q",
			podServiceAccount(pod), request.Spec.ServiceAccountName)), false
	}
	if !projectsSigner(pod, s.config.SignerName) {
		return Deny(DenyNoProjection, "The pod has no podCertificate volume for the signer "+s.config.SignerName), false
	}
	return s.config.Decide(ctx, request, pod), false
}

// podServiceAccount is the ServiceAccount a pod runs as. The API server
// sets default when the pod names none.
func podServiceAccount(pod *corev1.Pod) string {
	if pod.Spec.ServiceAccountName == "" {
		return "default"
	}
	return pod.Spec.ServiceAccountName
}

// projectsSigner reports whether the pod has a podCertificate projection
// of the signer. The kubelet sends a request only for such a projection,
// so a request for a pod without one came from somewhere else.
func projectsSigner(pod *corev1.Pod, signerName string) bool {
	for _, volume := range pod.Spec.Volumes {
		if volume.Projected == nil {
			continue
		}
		for _, source := range volume.Projected.Sources {
			if source.PodCertificate != nil && source.PodCertificate.SignerName == signerName {
				return true
			}
		}
	}
	return false
}

// issue signs the request's key and writes the leaf into its status.
func (s *Signer) issue(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, leaf Leaf,
	authority *Authority, now time.Time) time.Time {
	issued, err := s.sign(request, leaf, authority, now)
	if err != nil {
		return s.tryAgain(ctx, request, now, err)
	}
	named := leaf.URI
	if named == "" {
		named = leaf.CommonName
	}
	written := *request
	written.Status = certificatesv1.PodCertificateRequestStatus{
		Conditions: []metav1.Condition{{
			Type: certificatesv1.PodCertificateRequestConditionTypeIssued, Status: metav1.ConditionTrue,
			Reason: "Issued", Message: "Signed for " + named, LastTransitionTime: metav1.NewTime(now),
		}},
		CertificateChain: issued.PEM,
		NotBefore:        &metav1.Time{Time: issued.NotBefore},
		BeginRefreshAt:   &metav1.Time{Time: issued.BeginRefreshAt},
		NotAfter:         &metav1.Time{Time: issued.NotAfter},
	}
	if err := s.writeStatus(ctx, &written); err != nil {
		return s.afterFailedWrite(ctx, request, now, err)
	}
	s.forget(request)
	if s.config.Reports.Issued != nil {
		s.config.Reports.Issued(request, pod, issued)
	}
	return time.Time{}
}

// sign signs the key of the request's CSR, for the lesser of the setting
// and the request's maxExpirationSeconds.
func (s *Signer) sign(request *certificatesv1.PodCertificateRequest, leaf Leaf, authority *Authority, now time.Time) (Issued, error) {
	csr, err := x509.ParseCertificateRequest(request.Spec.StubPKCS10Request)
	if err != nil {
		return Issued{}, fmt.Errorf("reading the request's CSR: %w", err)
	}
	lifetime := s.config.Settings.LeafLifetime
	if request.Spec.MaxExpirationSeconds != nil {
		lifetime = min(lifetime, time.Duration(*request.Spec.MaxExpirationSeconds)*time.Second)
	}
	return authority.Sign(csr.PublicKey, leaf, lifetime, now)
}

// afterFailedWrite decides what a refused status write means. A request
// that is gone needs nothing. Every other refusal, such as a conflict or
// a notBefore that the API server's clock calls the future, is tried
// again after the wait.
func (s *Signer) afterFailedWrite(ctx context.Context, request *certificatesv1.PodCertificateRequest, now time.Time, err error) time.Time {
	if errors.Is(err, apiclient.ErrNotFound) {
		s.forget(request)
		return time.Time{}
	}
	return s.tryAgain(ctx, request, now, err)
}

// delay counts one more try of a request, and answers when the next
// try is due.
func (s *Signer) delay(request *certificatesv1.PodCertificateRequest, now time.Time, cause error) (int, time.Time) {
	key := requestKey(request)
	s.mutex.Lock()
	held := s.retries[key]
	held.tries++
	held.at = now.Add(min(FirstRetry<<min(held.tries-1, 16), LongestRetry))
	s.retries[key] = held
	s.mutex.Unlock()
	fmt.Fprintf(s.log, "%s: the certificate request %s for the signer %s: try %d of %d: %v\n",
		s.config.Component, key, s.config.SignerName, held.tries, TriesToFail, cause)
	return held.tries, held.at
}

// tryAgain schedules the next try of a request, and writes Failed when
// the request has used its tries.
func (s *Signer) tryAgain(ctx context.Context, request *certificatesv1.PodCertificateRequest, now time.Time, cause error) time.Time {
	tries, at := s.delay(request, now, cause)
	if tries < TriesToFail {
		return at
	}
	// Failed is final, so the signer writes it only on a request that is
	// still pending when it reads it again. A read that the API server
	// refuses says nothing about the request, so the request waits like
	// any other try and keeps its count.
	fresh, err := apiclient.Get[certificatesv1.PodCertificateRequest](s.config.Client.WithContext(ctx), requestPath(request))
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return at
	}
	if err != nil || settled(fresh) {
		s.forget(request)
		return time.Time{}
	}
	pod, _, _ := s.readPod(ctx, request, true)
	// The write of Failed can be refused too. The request then waits
	// like any other try. A call of tryAgain here would write Failed
	// again at once, with no end while the API server refuses it.
	message := fmt.Sprintf("The signer tried %d times: %v", TriesToFail, cause)
	if err := s.writeRefusal(ctx, fresh, pod, certificatesv1.PodCertificateRequestConditionTypeFailed,
		FailSigningFailed, message, now); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		fmt.Fprintf(s.log, "%s: the certificate request %s: writing Failed: %v\n", s.config.Component, requestKey(request), err)
		return at
	}
	s.forget(request)
	return time.Time{}
}

func (s *Signer) forget(request *certificatesv1.PodCertificateRequest) {
	s.mutex.Lock()
	delete(s.retries, requestKey(request))
	s.mutex.Unlock()
}

// deny writes Denied. A refused write is tried again after the wait,
// and never counts toward Failed, because the signer has decided the
// request and a refusal of the API server does not change the decision.
func (s *Signer) deny(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod,
	reason, message string, now time.Time) time.Time {
	err := s.writeRefusal(ctx, request, pod, certificatesv1.PodCertificateRequestConditionTypeDenied, reason, message, now)
	if err == nil || errors.Is(err, apiclient.ErrNotFound) {
		s.forget(request)
		return time.Time{}
	}
	_, at := s.delay(request, now, fmt.Errorf("writing Denied: %w", err))
	return at
}

// writeRefusal writes Denied or Failed, and posts an Event on the pod.
// The pod's leaf cannot be issued again, so a person fixes the cause and
// deletes the pod. A WrongNode denial is logged and posts no Event,
// because the kubelet of another node sent the request. An Event would
// let a compromised kubelet put a warning on any pod of any node, one
// for each request it sends. A pod of another uid replaced the pod that
// sent the request, so the refusal is logged, posts no Event on it, and
// reports no pod. It answers the error of a refused write, and the
// caller decides when to try the write again.
func (s *Signer) writeRefusal(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod,
	conditionType, reason, message string, now time.Time) error {
	refused := *request
	refused.Status = certificatesv1.PodCertificateRequestStatus{Conditions: []metav1.Condition{{
		Type: conditionType, Status: metav1.ConditionTrue, Reason: reason, Message: message,
		LastTransitionTime: metav1.NewTime(now),
	}}}
	if err := s.writeStatus(ctx, &refused); err != nil {
		return err
	}
	s.forget(request)
	if pod != nil && pod.UID != request.Spec.PodUID {
		s.logf("refused the certificate request %s/%s of the pod %s with uid %s, which the pod with uid %s replaced: %s: %s",
			request.Namespace, request.Name, request.Spec.PodName, request.Spec.PodUID, pod.UID, reason, message)
		pod = nil
	} else if reason == DenyWrongNode {
		s.logf("denied the certificate request %s/%s for the pod %s/%s: %s", request.Namespace, request.Name,
			request.Namespace, request.Spec.PodName, message)
	} else if pod != nil {
		event := reasonCertificateDenied
		if conditionType == certificatesv1.PodCertificateRequestConditionTypeFailed {
			event = reasonCertificateFailed
		}
		s.config.Recorder.Warning(events.ObjectReference{APIVersion: "v1", Kind: "Pod",
			Namespace: pod.Namespace, Name: pod.Name, UID: string(pod.UID)},
			s.config.CertificateReasonPrefix+event,
			fmt.Sprintf("The certificate request %s for the signer %s: %s: %s", request.Name, s.config.SignerName, reason, message))
	}
	if s.config.Reports.Refused != nil {
		s.config.Reports.Refused(request, pod, conditionType, reason, message)
	}
	return nil
}

func requestPath(request *certificatesv1.PodCertificateRequest) string {
	return "/apis/certificates.k8s.io/v1/namespaces/" + request.Namespace + "/podcertificaterequests/" + request.Name
}

// writeStatus sends the request's status.
func (s *Signer) writeStatus(ctx context.Context, request *certificatesv1.PodCertificateRequest) error {
	// A PodCertificateRequest has no value that JSON cannot encode.
	body, _ := json.Marshal(request)
	return s.config.Client.WithContext(ctx).RequestJSON(http.MethodPut, requestPath(request)+"/status", body, nil)
}
