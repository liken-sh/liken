package main

// The authority runs the CA and the signer in the leader, on its own
// goroutine, so a slow pass over the Brokers never holds a pod in
// ContainerCreating. A change to a request, to a bundle, or to the CA's
// Secret wakes it. Its timers are clocks: the deadline of a rotation
// step, the renewal of the CA, and the wait before a retry.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
)

// The API paths of the kinds the authority reads and writes.
const (
	certificatesPrefix  = "/apis/certificates.k8s.io/v1"
	bundlesPath         = certificatesPrefix + "/clustertrustbundles"
	accessReviewsPath   = "/apis/authorization.k8s.io/v1/subjectaccessreviews"
	signerRuleGroup     = "certificates.k8s.io"
	signerRuleResource  = "signers"
	signerRuleUseVerb   = "use"
	corePrefix          = "/api/v1/namespaces/"
	serviceAccountGroup = "system:serviceaccounts"
)

func requestPath(namespace, name string) string {
	return certificatesPrefix + "/namespaces/" + namespace + "/podcertificaterequests/" + name
}

func podPath(namespace, name string) string { return corePrefix + namespace + "/pods/" + name }

func secretPath(namespace, name string) string { return corePrefix + namespace + "/secrets/" + name }

// How long the signer waits before it tries a request again, at first
// and at most, and how many tries a request takes before the signer
// writes Failed. The API server deletes a request 15 minutes after its
// creation, so the tries end well before that.
const (
	firstRetry   = time.Second
	longestRetry = 2 * time.Minute
	triesToFail  = 8
)

// How long the authority waits before it reads the CA's Secret again
// after a read or a write of the CA failed.
const caRetryWait = 30 * time.Second

// authority is the CA and the signer.
type authority struct {
	client    *apiclient.Client
	recorder  *events.Recorder
	settings  settings
	namespace string
	log       io.Writer

	// The sources the authority reads, from the operator's watches.
	requests func() []certificatesv1.PodCertificateRequest
	bundles  func() []certificatesv1.ClusterTrustBundle
	brokers  func(namespace, name string) (*broker, bool)
	// ready reports whether every watch that the authority reads is
	// synced: it has read its collection, and the API server has not
	// refused its watch since. A store that is not synced can lack an
	// object that exists.
	ready func() bool

	wake chan struct{}

	mutex   sync.Mutex
	retries map[string]retry
	// signing is the CA the authority signs from, and trusted is every
	// CA of the bundles, from its last round. The operator's own
	// certificate comes from them (identity.go).
	signing *caPair
	trusted []*x509.Certificate
}

// retry is the wait of one request that the signer tries again.
type retry struct {
	tries int
	at    time.Time
}

func newAuthority(client *apiclient.Client, recorder *events.Recorder, s settings, namespace string) *authority {
	return &authority{
		client: client, recorder: recorder, settings: s, namespace: namespace,
		log:     io.Discard,
		wake:    make(chan struct{}, 1),
		retries: map[string]retry{},
	}
}

// run answers each wake until ctx ends. The watches wake it on every
// change, so it sets a timer only for a time that a round names.
func (a *authority) run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		next := a.round(ctx, time.Now())
		var due <-chan time.Time
		timer.Stop()
		if !next.IsZero() {
			timer.Reset(max(time.Until(next), 0))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-due:
		}
	}
}

// round brings the CA one step on and answers every pending request. It
// returns the next time something is due, or zero.
func (a *authority) round(ctx context.Context, now time.Time) time.Time {
	if !a.ready() {
		return time.Time{}
	}
	state, caOK, retry := a.reconcileCA(ctx, now)
	next := time.Time{}
	if caOK {
		next = nextCAWake(state, a.settings)
		a.mutex.Lock()
		a.signing, a.trusted = state.issuing, state.trusted()
		a.mutex.Unlock()
	}
	if retry && (next.IsZero() || now.Add(caRetryWait).Before(next)) {
		next = now.Add(caRetryWait)
	}
	if !caOK || state.issuing == nil {
		return next
	}
	pending := map[string]bool{}
	for _, request := range a.requests() {
		if request.Spec.SignerName != signerName || requestSettled(&request) {
			continue
		}
		pending[request.Namespace+"/"+request.Name] = true
		if due := a.handle(ctx, &request, state.issuing, now); !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	// The API server deletes a request 15 minutes after it was created,
	// so the wait of a request that is gone is dropped.
	a.mutex.Lock()
	for key := range a.retries {
		if !pending[key] {
			delete(a.retries, key)
		}
	}
	a.mutex.Unlock()
	return next
}

// handle answers one pending request, and returns when to try it again,
// or zero.
func (a *authority) handle(ctx context.Context, request *certificatesv1.PodCertificateRequest, ca *caPair, now time.Time) time.Time {
	key := request.Namespace + "/" + request.Name
	a.mutex.Lock()
	waiting, retrying := a.retries[key]
	a.mutex.Unlock()
	if retrying && now.Before(waiting.at) {
		return waiting.at
	}
	// No watch has the client pods, which can be any pod in the
	// cluster, so the signer reads each one from the API server. That
	// read is also the one a final denial needs.
	pod, err := a.servedPod(ctx, request.Namespace, request.Spec.PodName)
	if err != nil {
		return a.tryAgain(ctx, request, now, fmt.Errorf("reading the pod: %w", err))
	}
	outcome := decideRequest(request, pod)
	if outcome.wait {
		a.forget(request)
		return time.Time{}
	}
	if !outcome.check {
		if err := a.refuse(ctx, request, pod, certificatesv1.PodCertificateRequestConditionTypeDenied,
			outcome.reason, outcome.message, now); err != nil {
			return a.afterFailedWrite(ctx, request, now, err)
		}
		return time.Time{}
	}
	permitted, err := a.mayUse(ctx, request.Namespace, request.Spec.ServiceAccountName)
	if err != nil {
		return a.tryAgain(ctx, request, now, fmt.Errorf("asking whether the ServiceAccount may use the signer: %w", err))
	}
	if !permitted {
		if err := a.refuse(ctx, request, pod, certificatesv1.PodCertificateRequestConditionTypeDenied, denyNotPermitted,
			fmt.Sprintf("the ServiceAccount %s/%s may not use the signer %s; bind it to the ClusterRole %s",
				request.Namespace, request.Spec.ServiceAccountName, signerName, clientRoleName), now); err != nil {
			return a.afterFailedWrite(ctx, request, now, err)
		}
		return time.Time{}
	}
	names, err := a.serverNames(ctx, pod)
	if err != nil {
		return a.tryAgain(ctx, request, now, err)
	}
	leaf, err := signLeaf(request, names, ca, a.settings, now)
	if err != nil {
		return a.tryAgain(ctx, request, now, err)
	}
	issued := *request
	issued.Status = certificatesv1.PodCertificateRequestStatus{
		Conditions: []metav1.Condition{{
			Type: certificatesv1.PodCertificateRequestConditionTypeIssued, Status: metav1.ConditionTrue,
			Reason: "Issued", Message: "signed for " + identity(request.Namespace, request.Spec.ServiceAccountName),
			LastTransitionTime: metav1.NewTime(now),
		}},
		CertificateChain: leaf.chain,
		NotBefore:        &metav1.Time{Time: leaf.notBefore},
		BeginRefreshAt:   &metav1.Time{Time: leaf.beginRefreshAt},
		NotAfter:         &metav1.Time{Time: leaf.notAfter},
	}
	if err := a.writeStatus(ctx, &issued); err != nil {
		return a.afterFailedWrite(ctx, request, now, err)
	}
	a.forget(request)
	return time.Time{}
}

// serverNames answers the DNS names of the pod's certificate: the
// names of a managed Broker's Service for the Broker's own pod, and
// none for any other pod. A pod is the broker's when it claims the
// Broker (claimedBroker) and its ServiceAccount is the one that the
// operator created for the Broker. A ServiceAccount of the same name
// that a person created means that the Broker is NameInUse, and its
// pods are not the broker's.
//
// The signer reads the ServiceAccount from the API server, as it reads
// the pod. The watch of ServiceAccounts selects only the ones that the
// operator created, it can be behind the operator's own create, and
// after a refused watch it can lack one that exists. The kubelet keeps
// a certificate until its beginRefreshAt, two thirds of its life, so a
// broker's pod that got a certificate with no names from a stale store
// would fail every client's check of its name for that time.
func (a *authority) serverNames(ctx context.Context, pod *corev1.Pod) ([]string, error) {
	name := claimedBroker(pod)
	if name == "" {
		return nil, nil
	}
	b, found := a.brokers(pod.Namespace, name)
	if !found || !b.managed() {
		return nil, nil
	}
	account, err := apiclient.Get[ownedObject](a.client.WithContext(ctx), serviceAccounts.collectionPath(pod.Namespace)+"/"+name)
	if errors.Is(err, apiclient.ErrNotFound) {
		// The operator creates the ServiceAccount again from the event
		// of its deletion, so a later try finds it.
		return nil, fmt.Errorf("the pod runs as the ServiceAccount %s of the Broker %s, and the ServiceAccount does not exist", name, name)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the ServiceAccount %s of the Broker %s: %w", name, name, err)
	}
	if !account.ownedBy(b) {
		return nil, nil
	}
	return brokerServerNames(pod.Namespace, name), nil
}

// mayUse asks the API server whether the ServiceAccount may use the
// signer in its namespace. The review names the namespace, so a
// RoleBinding there counts as well as a ClusterRoleBinding.
func (a *authority) mayUse(ctx context.Context, namespace, serviceAccount string) (bool, error) {
	review := authorizationv1.SubjectAccessReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SubjectAccessReview"},
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   commonName(namespace, serviceAccount),
			Groups: []string{serviceAccountGroup, serviceAccountGroup + ":" + namespace, "system:authenticated"},
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: namespace, Group: signerRuleGroup, Resource: signerRuleResource,
				Verb: signerRuleUseVerb, Name: signerName,
			},
		},
	}
	body, err := json.Marshal(review)
	if err != nil {
		return false, err
	}
	var answer authorizationv1.SubjectAccessReview
	if err := a.client.WithContext(ctx).RequestJSON(http.MethodPost, accessReviewsPath, body, &answer); err != nil {
		return false, err
	}
	return answer.Status.Allowed && !answer.Status.Denied, nil
}

// servedPod answers the pod from the API server. A pod the API server
// answers as absent is nil.
func (a *authority) servedPod(ctx context.Context, namespace, name string) (*corev1.Pod, error) {
	pod, err := apiclient.Get[corev1.Pod](a.client.WithContext(ctx), podPath(namespace, name))
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	return pod, err
}

// afterFailedWrite decides what a refused status write means. A request
// that is gone needs nothing. Every other refusal, such as a conflict or
// a notBefore that the API server's clock calls the future, is tried
// again after the wait.
func (a *authority) afterFailedWrite(ctx context.Context, request *certificatesv1.PodCertificateRequest, now time.Time, err error) time.Time {
	if errors.Is(err, apiclient.ErrNotFound) {
		a.forget(request)
		return time.Time{}
	}
	return a.tryAgain(ctx, request, now, err)
}

// tryAgain schedules the next try of a request, and writes Failed when
// the request has used its tries.
func (a *authority) tryAgain(ctx context.Context, request *certificatesv1.PodCertificateRequest, now time.Time, cause error) time.Time {
	key := request.Namespace + "/" + request.Name
	a.mutex.Lock()
	held := a.retries[key]
	held.tries++
	wait := min(firstRetry<<min(held.tries-1, 16), longestRetry)
	held.at = now.Add(wait)
	a.retries[key] = held
	a.mutex.Unlock()
	fmt.Fprintf(a.log, "mqtt-operator: the certificate request %s: try %d of %d: %v\n", key, held.tries, triesToFail, cause)
	if held.tries < triesToFail {
		return held.at
	}
	// Failed is final, so the signer writes it only on a request that is
	// still pending when it reads it again.
	fresh, err := apiclient.Get[certificatesv1.PodCertificateRequest](a.client.WithContext(ctx), requestPath(request.Namespace, request.Name))
	if err != nil || requestSettled(fresh) {
		a.forget(request)
		return time.Time{}
	}
	pod, _ := a.servedPod(ctx, request.Namespace, request.Spec.PodName)
	// The write of Failed can be refused too. The request then waits
	// like any other try. Without the wait, the refusal would call
	// tryAgain again at once, and each call would write Failed again
	// with no end while the API server refuses it.
	if err := a.refuse(ctx, fresh, pod, certificatesv1.PodCertificateRequestConditionTypeFailed, failSigningFailed, cause.Error(), now); err != nil {
		fmt.Fprintf(a.log, "mqtt-operator: the certificate request %s: writing Failed: %v\n", key, err)
		return held.at
	}
	return time.Time{}
}

func (a *authority) forget(request *certificatesv1.PodCertificateRequest) {
	a.mutex.Lock()
	delete(a.retries, request.Namespace+"/"+request.Name)
	a.mutex.Unlock()
}

// refuse writes Denied or Failed, and posts an Event on the pod. The
// pod's certificate cannot be issued again, so a person fixes the cause
// and deletes the pod. A WrongNode denial posts no Event, because
// another node sent that request, and the pod's own certificate is not
// affected. refuse answers the error of a refused write, and the caller
// decides when to try the write again.
func (a *authority) refuse(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod,
	conditionType, reason, message string, now time.Time) error {
	refused := *request
	refused.Status = certificatesv1.PodCertificateRequestStatus{Conditions: []metav1.Condition{{
		Type: conditionType, Status: metav1.ConditionTrue, Reason: reason, Message: message,
		LastTransitionTime: metav1.NewTime(now),
	}}}
	if err := a.writeStatus(ctx, &refused); err != nil {
		return err
	}
	a.forget(request)
	if pod == nil || reason == denyWrongNode {
		return nil
	}
	event := reasonCertificateDenied
	if conditionType == certificatesv1.PodCertificateRequestConditionTypeFailed {
		event = reasonCertificateFailed
	}
	a.recorder.Warning(events.ObjectReference{APIVersion: "v1", Kind: "Pod",
		Namespace: pod.Namespace, Name: pod.Name, UID: string(pod.UID)},
		event, fmt.Sprintf("The certificate request %s for the signer %s: %s: %s", request.Name, signerName, reason, message))
	return nil
}

// writeStatus sends the request's status.
func (a *authority) writeStatus(ctx context.Context, request *certificatesv1.PodCertificateRequest) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return a.client.WithContext(ctx).RequestJSON(http.MethodPut, requestPath(request.Namespace, request.Name)+"/status", body, nil)
}

// reconcileCA reads the Secret, takes the CA one step on, writes the
// Secret, and makes the bundles match. It answers the state, whether the
// authority may sign from it, and whether a step failed and must be
// tried again after caRetryWait.
//
// The Secret is read from the API server on each round, not from a
// watch, because the operator writes it in the same round and acts on
// what it wrote, and a round runs only when something woke it.
func (a *authority) reconcileCA(ctx context.Context, now time.Time) (caState, bool, bool) {
	secret, err := apiclient.Get[corev1.Secret](a.client.WithContext(ctx), secretPath(a.namespace, caSecretName))
	exists := err == nil
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		fmt.Fprintf(a.log, "mqtt-operator: reading the CA: %v\n", err)
		return caState{}, false, true
	}
	if !exists {
		secret = &corev1.Secret{}
	}
	state, err := decodeCAState(secret.Data, secret.Annotations)
	if err != nil {
		// A person has to correct the Secret, and its change wakes the
		// authority, so no retry would help.
		fmt.Fprintf(a.log, "mqtt-operator: the Secret %s/%s does not contain a CA the operator can read: %v\n",
			a.namespace, caSecretName, err)
		return caState{}, false, false
	}
	for range 3 {
		next, posted, changed, err := advanceCA(state, a.settings, a.publishedCAs(), now)
		if err != nil {
			fmt.Fprintf(a.log, "mqtt-operator: minting a CA: %v\n", err)
			return state, false, true
		}
		if !changed {
			break
		}
		if secret, err = a.writeCA(ctx, secret, next, exists); err != nil {
			fmt.Fprintf(a.log, "mqtt-operator: writing the CA: %v\n", err)
			return state, false, true
		}
		exists = true
		state = next
		for _, event := range posted {
			a.postCAEvent(secret, event)
		}
	}
	retry := false
	if err := a.syncBundles(ctx, state); err != nil {
		fmt.Fprintf(a.log, "mqtt-operator: publishing the CA bundles: %v\n", err)
		retry = true
	}
	return state, true, retry
}

// publishedCAs is the CA certificates the bundles contain now.
func (a *authority) publishedCAs() []*x509.Certificate {
	var certs []*x509.Certificate
	for _, bundle := range a.bundles() {
		if bundle.Spec.SignerName != signerName {
			continue
		}
		parsed, err := decodeCerts([]byte(bundle.Spec.TrustBundle))
		if err == nil {
			certs = append(certs, parsed...)
		}
	}
	return certs
}

// writeCA writes the state into the Secret, and creates the Secret when
// it does not exist.
func (a *authority) writeCA(ctx context.Context, secret *corev1.Secret, state caState, exists bool) (*corev1.Secret, error) {
	data, annotations, err := state.encode(secret.Annotations)
	if err != nil {
		return nil, err
	}
	written := secret.DeepCopy()
	written.APIVersion, written.Kind = "v1", "Secret"
	written.Name, written.Namespace = caSecretName, a.namespace
	written.Type = corev1.SecretTypeOpaque
	written.Data, written.Annotations = data, annotations
	body, err := json.Marshal(written)
	if err != nil {
		return nil, err
	}
	answer := &corev1.Secret{}
	method, path := http.MethodPut, secretPath(a.namespace, caSecretName)
	if !exists {
		method, path = http.MethodPost, corePrefix+a.namespace+"/secrets"
	}
	if err := a.client.WithContext(ctx).RequestJSON(method, path, body, answer); err != nil {
		return nil, err
	}
	return answer, nil
}

// postCAEvent posts one Event on the Secret.
func (a *authority) postCAEvent(secret *corev1.Secret, event caEvent) {
	object := events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: a.namespace,
		Name: caSecretName, UID: string(secret.UID)}
	if event.warning {
		a.recorder.Warning(object, event.reason, event.message)
		return
	}
	a.recorder.Normal(object, event.reason, event.message)
}

// bundleName names the ClusterTrustBundle of one CA. The API server
// requires a bundle with a signer name to be named with that signer name,
// with ':' in place of '/', and a suffix.
func bundleName(serial string) string {
	return strings.ReplaceAll(signerName, "/", ":") + ":" + serial
}

// syncBundles creates a bundle for each trusted CA, and deletes each
// bundle of the signer that names no trusted CA.
func (a *authority) syncBundles(ctx context.Context, state caState) error {
	wanted := map[string]string{}
	for _, cert := range state.trusted() {
		wanted[bundleName(cert.SerialNumber.Text(16))] = string(encodeCerts([]*x509.Certificate{cert}))
	}
	held := map[string]bool{}
	var failures []error
	for _, bundle := range a.bundles() {
		if bundle.Spec.SignerName != signerName {
			continue
		}
		held[bundle.Name] = true
		if _, keep := wanted[bundle.Name]; keep {
			continue
		}
		err := a.client.WithContext(ctx).RequestJSON(http.MethodDelete, bundlesPath+"/"+url.PathEscape(bundle.Name), nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			failures = append(failures, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		if held[name] {
			continue
		}
		bundle := certificatesv1.ClusterTrustBundle{
			TypeMeta: metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
			ObjectMeta: metav1.ObjectMeta{Name: name,
				Labels: map[string]string{bundleLabel: bundleLabelValue}},
			Spec: certificatesv1.ClusterTrustBundleSpec{SignerName: signerName, TrustBundle: wanted[name]},
		}
		body, err := json.Marshal(bundle)
		if err != nil {
			return err
		}
		err = a.client.WithContext(ctx).RequestJSON(http.MethodPost, bundlesPath, body, nil)
		if err != nil && !errors.Is(err, apiclient.ErrConflict) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
