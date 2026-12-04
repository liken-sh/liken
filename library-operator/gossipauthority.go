//go:build !pod

package main

// The gossip authority runs the CA and the signer in the leader (plan
// 104), on its own goroutine, so a slow pass never holds a pod in
// ContainerCreating. A change to a request, to a bundle, or to the CA's
// Secret wakes it. Its timers are clocks: the deadline of a rotation step,
// the renewal of the CA, and the wait before a retry.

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
	"sync/atomic"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
)

// The API paths of the kinds the authority writes.
const (
	certificatesPrefix = "/apis/certificates.k8s.io/v1"
	bundlesPath        = certificatesPrefix + "/clustertrustbundles"
)

func requestPath(namespace, name string) string {
	return certificatesPrefix + "/namespaces/" + namespace + "/podcertificaterequests/" + name
}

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
// after a read or a write of the CA failed. The timer is a clock: the
// wait before a retry.
const caRetryWait = 30 * time.Second

// gossipAuthority is the CA and the signer.
type gossipAuthority struct {
	client    *apiclient.Client
	recorder  *events.Recorder
	metrics   *metrics
	settings  gossipSettings
	namespace string
	log       io.Writer

	// The sources the authority reads. The process reads them from its
	// watches, and a test from what it holds.
	requests func() []certificatesv1.PodCertificateRequest
	bundles  func() []certificatesv1.ClusterTrustBundle
	// cachedPod answers a member pod from the operator's watches.
	cachedPod func(namespace, name string) (*Pod, bool)
	// ready reports whether every watch the authority reads has read its
	// collection once. The signer handles no request before, because a
	// pod that is not in a cache that has not been read is not absent.
	ready func() bool

	// isServed is set once the cluster has answered a list of the
	// requests, and isListed once it has answered with the list or with
	// an answer that it does not serve the kind.
	isServed atomic.Bool
	isListed atomic.Bool

	wake     chan struct{}
	passWake chan<- struct{}

	mutex   sync.Mutex
	ca      caState
	retries map[string]retry
}

// retry is the wait of one request that the signer tries again.
type retry struct {
	tries int
	at    time.Time
}

func newGossipAuthority(client *apiclient.Client, recorder *events.Recorder, m *metrics,
	settings gossipSettings, namespace string, passWake chan<- struct{}) *gossipAuthority {
	return &gossipAuthority{
		client: client, recorder: recorder, metrics: m, settings: settings, namespace: namespace,
		log:      io.Discard,
		wake:     make(chan struct{}, 1),
		passWake: passWake,
		retries:  map[string]retry{},
	}
}

// served is part of gossipAuthorityFacts.
func (a *gossipAuthority) served() bool { return a.isServed.Load() }

// listed is part of gossipAuthorityFacts.
func (a *gossipAuthority) listed() bool { return a.isListed.Load() }

// markServed records the first successful list of the requests, and
// wakes the pass, which writes GossipSecured again.
func (a *gossipAuthority) markServed() {
	a.isListed.Store(true)
	if !a.isServed.Swap(true) {
		poke(a.passWake)
	}
	poke(a.wake)
}

// markUnserved records that the cluster answered the list of the
// requests by saying that it does not serve them, and wakes the pass,
// which reports CertificatesUnavailable. Any other failure of the list
// says nothing about the cluster, so it changes nothing.
func (a *gossipAuthority) markUnserved() {
	if !a.isListed.Swap(true) {
		poke(a.passWake)
	}
}

// run answers each wake until ctx ends. The watches wake it on every
// change, so it sets a timer only for a time that a round names.
func (a *gossipAuthority) run(ctx context.Context) {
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
func (a *gossipAuthority) round(ctx context.Context, now time.Time) time.Time {
	if !a.ready() {
		return time.Time{}
	}
	state, caOK, retry := a.reconcileCA(ctx, now)
	next := time.Time{}
	if caOK {
		next = nextCAWake(state, a.settings)
	}
	if retry && (next.IsZero() || now.Add(caRetryWait).Before(next)) {
		next = now.Add(caRetryWait)
	}
	if !caOK || state.issuing == nil || !a.served() {
		return next
	}
	for _, request := range a.requests() {
		if request.Spec.SignerName != gossipSignerName || requestSettled(&request) {
			continue
		}
		if due := a.handle(ctx, &request, state.issuing, now); !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	return next
}

// handle answers one pending request, and returns when to try it again,
// or zero.
func (a *gossipAuthority) handle(ctx context.Context, request *certificatesv1.PodCertificateRequest,
	ca *caPair, now time.Time) time.Time {
	key := request.Namespace + "/" + request.Name
	a.mutex.Lock()
	waiting, retrying := a.retries[key]
	a.mutex.Unlock()
	if retrying && now.Before(waiting.at) {
		return waiting.at
	}
	pod, err := a.readPod(ctx, request.Namespace, request.Spec.PodName)
	if err != nil {
		return a.tryAgain(ctx, request, now, fmt.Errorf("reading the pod: %w", err))
	}
	outcome := decideRequest(request, pod)
	if !outcome.issue {
		// The watches can hold an older pod than the API server: one not
		// bound yet, or an earlier pod of the same name. A denial is final,
		// so the signer decides it on the pod the API server answers now.
		if pod, err = a.servedPod(ctx, request.Namespace, request.Spec.PodName); err != nil {
			return a.tryAgain(ctx, request, now, fmt.Errorf("reading the pod: %w", err))
		}
		outcome = decideRequest(request, pod)
	}
	if outcome.wait {
		a.forget(request)
		return time.Time{}
	}
	if !outcome.issue {
		return a.refuse(ctx, request, pod, certificatesv1.PodCertificateRequestConditionTypeDenied,
			outcome.reason, outcome.message, now)
	}
	leaf, err := signLeaf(request, outcome.store, ca, a.settings, now)
	if err != nil {
		return a.tryAgain(ctx, request, now, err)
	}
	issued := *request
	issued.Status = certificatesv1.PodCertificateRequestStatus{
		Conditions: []metav1.Condition{{
			Type: certificatesv1.PodCertificateRequestConditionTypeIssued, Status: metav1.ConditionTrue,
			Reason: "Issued", Message: "signed for " + gossipIdentity(request.Namespace, outcome.store),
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
	// The pass reads when each member's certificate expires from the
	// pod, so the fact survives a restart of the operator. The same
	// write clears a refusal the pod recorded for the store. A failed
	// write costs the condition that fact until the next refresh, and the
	// certificate stands.
	err = a.recordPod(ctx, pod, map[string]any{
		notBeforeAnnotation(outcome.store): leaf.notBefore.UTC().Format(time.RFC3339),
		notAfterAnnotation(outcome.store):  leaf.notAfter.UTC().Format(time.RFC3339),
		refusedAnnotation(outcome.store):   nil,
	})
	if err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: recording the certificate of %s/%s on the pod: %v\n",
			request.Namespace, request.Spec.PodName, err)
	}
	a.forget(request)
	a.metrics.countRequest(outcomeIssued, "")
	return time.Time{}
}

// readPod answers the pod from the watches, and from the API server when
// the watches do not hold it yet. A pod the API server answers as absent
// is nil.
func (a *gossipAuthority) readPod(ctx context.Context, namespace, name string) (*Pod, error) {
	if pod, found := a.cachedPod(namespace, name); found {
		return pod, nil
	}
	return a.servedPod(ctx, namespace, name)
}

// servedPod answers the pod from the API server. A pod the API server
// answers as absent is nil.
func (a *gossipAuthority) servedPod(ctx context.Context, namespace, name string) (*Pod, error) {
	pod, err := GetPod(ctx, a.client, namespace, name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	return pod, err
}

// afterFailedWrite decides what a refused status write means. A
// conflict means the request changed, so the signer reads it again
// before it tries. A request that is gone needs nothing. Every other
// refusal, such as a notBefore that the API server's clock calls the
// future, is tried again after the wait.
func (a *gossipAuthority) afterFailedWrite(ctx context.Context, request *certificatesv1.PodCertificateRequest,
	now time.Time, err error) time.Time {
	if errors.Is(err, apiclient.ErrNotFound) {
		a.forget(request)
		return time.Time{}
	}
	return a.tryAgain(ctx, request, now, err)
}

// tryAgain schedules the next try of a request, and writes Failed when
// the request has used its tries.
func (a *gossipAuthority) tryAgain(ctx context.Context, request *certificatesv1.PodCertificateRequest,
	now time.Time, cause error) time.Time {
	key := request.Namespace + "/" + request.Name
	a.mutex.Lock()
	held := a.retries[key]
	held.tries++
	wait := min(firstRetry<<min(held.tries-1, 16), longestRetry)
	held.at = now.Add(wait)
	a.retries[key] = held
	a.mutex.Unlock()
	fmt.Fprintf(a.log, "library.liken.sh: the gossip certificate request %s: try %d of %d: %v\n",
		key, held.tries, triesToFail, cause)
	if held.tries < triesToFail {
		return held.at
	}
	// Failed is final, so the signer writes it only on a request that is
	// still pending when it reads it again.
	fresh, err := apiclient.Get[certificatesv1.PodCertificateRequest](a.client.WithContext(ctx),
		requestPath(request.Namespace, request.Name))
	if err != nil || requestSettled(fresh) {
		a.forget(request)
		return time.Time{}
	}
	pod, _ := a.servedPod(ctx, request.Namespace, request.Spec.PodName)
	return a.refuse(ctx, fresh, pod, certificatesv1.PodCertificateRequestConditionTypeFailed,
		failSigningFailed, cause.Error(), now)
}

func (a *gossipAuthority) forget(request *certificatesv1.PodCertificateRequest) {
	a.mutex.Lock()
	delete(a.retries, request.Namespace+"/"+request.Name)
	a.mutex.Unlock()
}

// refuse writes Denied or Failed, posts an Event on the pod, and records
// the refusal on a member pod for GossipSecured. The pod stays: its
// certificate cannot be issued again, so a person fixes the cause and
// deletes it. A WrongNode denial is not recorded, because another node
// sent that request, and the pod's own certificate is not affected.
func (a *gossipAuthority) refuse(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *Pod,
	conditionType, reason, message string, now time.Time) time.Time {
	refused := *request
	refused.Status = certificatesv1.PodCertificateRequestStatus{Conditions: []metav1.Condition{{
		Type: conditionType, Status: metav1.ConditionTrue, Reason: reason, Message: message,
		LastTransitionTime: metav1.NewTime(now),
	}}}
	if err := a.writeStatus(ctx, &refused); err != nil {
		return a.afterFailedWrite(ctx, request, now, err)
	}
	a.forget(request)
	outcome, event := outcomeDenied, reasonCertificateDenied
	if conditionType == certificatesv1.PodCertificateRequestConditionTypeFailed {
		outcome, event = outcomeFailed, reasonCertificateFailed
	}
	a.metrics.countRequest(outcome, reason)
	if pod == nil {
		return time.Time{}
	}
	a.recorder.Warning(events.ObjectReference{APIVersion: podAPIVersion, Kind: "Pod",
		Namespace: pod.Metadata.Namespace, Name: pod.Metadata.Name, UID: pod.Metadata.UID},
		event, fmt.Sprintf("the gossip certificate request %s: %s: %s", request.Name, reason, message))
	store := gossipStore(request.Spec.UnverifiedUserAnnotations[gossipStoreAnnotation])
	if !isMemberPod(pod) || reason == denyWrongNode || store != gossipCatalogStore && store != gossipProgressStore {
		return time.Time{}
	}
	err := a.recordPod(ctx, pod, map[string]any{refusedAnnotation(store): reason + " " + now.UTC().Format(time.RFC3339)})
	if err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: recording the refused certificate on the pod %s/%s: %v\n",
			pod.Metadata.Namespace, pod.Metadata.Name, err)
	}
	poke(a.passWake)
	return time.Time{}
}

// recordPod sets the annotations on the pod with a merge patch, and
// removes each one whose value is nil. A pod that is gone needs no
// record.
func (a *gossipAuthority) recordPod(ctx context.Context, pod *Pod, annotations map[string]any) error {
	body, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": annotations}})
	if err != nil {
		return err
	}
	err = a.client.WithContext(ctx).Request(http.MethodPatch, podsPath(pod.Metadata.Namespace)+"/"+pod.Metadata.Name,
		mergePatchType, body, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// writeStatus sends the request's status.
func (a *gossipAuthority) writeStatus(ctx context.Context, request *certificatesv1.PodCertificateRequest) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return a.client.WithContext(ctx).RequestJSON(http.MethodPut,
		requestPath(request.Namespace, request.Name)+"/status", body, nil)
}

// reconcileCA reads the Secret, takes the CA one step on, writes the
// Secret, and makes the bundles match. It answers the state, whether the
// authority may sign from it, and whether a step failed and must be
// tried again after caRetryWait.
func (a *gossipAuthority) reconcileCA(ctx context.Context, now time.Time) (caState, bool, bool) {
	secret, err := apiclient.Get[corev1.Secret](a.client.WithContext(ctx), secretPath(a.namespace, gossipCASecret))
	exists := err == nil
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		fmt.Fprintf(a.log, "library.liken.sh: reading the gossip CA: %v\n", err)
		return caState{}, false, true
	}
	if !exists {
		secret = &corev1.Secret{}
	}
	state, err := decodeCAState(secret.Data, secret.Annotations)
	if err != nil {
		// A person has to correct the Secret, and its change wakes the
		// authority, so no retry would help.
		fmt.Fprintf(a.log, "library.liken.sh: the Secret %s/%s does not hold a CA the operator can read: %v\n",
			a.namespace, gossipCASecret, err)
		return caState{}, false, false
	}
	if _, compromised := secret.Annotations[caCompromisedAnnotation]; compromised && exists {
		return a.handleCompromised(ctx, secret, state, now)
	}
	for range 3 {
		next, posted, changed, err := advanceCA(state, a.settings, a.publishedCAs(), now)
		if err != nil {
			fmt.Fprintf(a.log, "library.liken.sh: minting a gossip CA: %v\n", err)
			return state, false, true
		}
		if !changed {
			break
		}
		if secret, err = a.writeCA(ctx, secret, next, exists, nil); err != nil {
			fmt.Fprintf(a.log, "library.liken.sh: writing the gossip CA: %v\n", err)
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
		fmt.Fprintf(a.log, "library.liken.sh: publishing the gossip CA bundles: %v\n", err)
		retry = true
	}
	a.remember(state)
	return state, true, retry
}

// handleCompromised runs the compromise procedure: a new CA, bundles
// that hold it alone, each member pod created before the procedure
// started deleted at once, and then the annotation removed. The signer
// signs from the new CA as soon as the Secret records it, so a member
// that starts again gets its certificate while the procedure continues.
// Each step is safe to run again, so a restart continues the procedure.
func (a *gossipAuthority) handleCompromised(ctx context.Context, secret *corev1.Secret, state caState, now time.Time) (caState, bool, bool) {
	fresh, changed, err := handleCompromise(state, a.settings, now)
	if err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: minting a gossip CA after a compromise: %v\n", err)
		return state, false, true
	}
	if changed {
		if secret, err = a.writeCA(ctx, secret, fresh, true, nil); err != nil {
			fmt.Fprintf(a.log, "library.liken.sh: writing the gossip CA after a compromise: %v\n", err)
			return state, false, true
		}
	}
	a.remember(fresh)
	if err := a.syncBundles(ctx, fresh); err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: publishing the gossip CA bundles after a compromise: %v\n", err)
		return fresh, true, true
	}
	// The start is recorded only once the bundles no longer hold the old
	// CA, so a pod created after it projects the new CA alone.
	if fresh.compromiseStarted.IsZero() {
		fresh.compromiseStarted = now.Truncate(time.Second)
		if secret, err = a.writeCA(ctx, secret, fresh, true, nil); err != nil {
			fmt.Fprintf(a.log, "library.liken.sh: recording the start of the compromise procedure: %v\n", err)
			return fresh, true, true
		}
		a.remember(fresh)
	}
	deleted, err := a.deleteMembers(ctx, fresh.compromiseStarted)
	if err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: deleting the gossip members after a compromise: %v\n", err)
		return fresh, true, true
	}
	done := fresh
	done.compromiseMinted, done.compromiseStarted = "", time.Time{}
	if secret, err = a.writeCA(ctx, secret, done, true, []string{caCompromisedAnnotation}); err != nil {
		fmt.Fprintf(a.log, "library.liken.sh: clearing the compromise annotation: %v\n", err)
		return fresh, true, true
	}
	a.postCAEvent(secret, caEvent{reasonCACompromiseHandled, fmt.Sprintf(
		"replaced every gossip CA with %s and deleted %d pods with an agent", done.issuing.serial(), deleted), true})
	a.remember(done)
	return done, true, false
}

// remember keeps the state for the metrics and the next round.
func (a *gossipAuthority) remember(state caState) {
	a.mutex.Lock()
	a.ca = state
	a.mutex.Unlock()
	if state.issuing != nil {
		a.metrics.observeCA(state.issuing.cert.NotAfter, state.step)
	}
}

// publishedCAs is the CA certificates the bundles hold now.
func (a *gossipAuthority) publishedCAs() []*x509.Certificate {
	var certs []*x509.Certificate
	for _, bundle := range a.bundles() {
		if bundle.Spec.SignerName != gossipSignerName {
			continue
		}
		parsed, err := decodeCerts([]byte(bundle.Spec.TrustBundle))
		if err == nil {
			certs = append(certs, parsed...)
		}
	}
	return certs
}

// writeCA writes the state into the Secret, creating it when it does
// not exist. drop names annotations to remove.
func (a *gossipAuthority) writeCA(ctx context.Context, secret *corev1.Secret, state caState, exists bool, drop []string) (*corev1.Secret, error) {
	data, annotations, err := state.encode(secret.Annotations)
	if err != nil {
		return nil, err
	}
	for _, key := range drop {
		delete(annotations, key)
	}
	written := secret.DeepCopy()
	written.APIVersion, written.Kind = "v1", "Secret"
	written.Name, written.Namespace = gossipCASecret, a.namespace
	written.Type = corev1.SecretTypeOpaque
	written.Data, written.Annotations = data, annotations
	body, err := json.Marshal(written)
	if err != nil {
		return nil, err
	}
	answer := &corev1.Secret{}
	method, path := http.MethodPut, secretPath(a.namespace, gossipCASecret)
	if !exists {
		method, path = http.MethodPost, corePrefix+a.namespace+"/secrets"
	}
	if err := a.client.WithContext(ctx).RequestJSON(method, path, body, answer); err != nil {
		return nil, err
	}
	return answer, nil
}

// postCAEvent posts one Event on the Secret.
func (a *gossipAuthority) postCAEvent(secret *corev1.Secret, event caEvent) {
	object := events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: a.namespace,
		Name: gossipCASecret, UID: string(secret.UID)}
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
	return strings.ReplaceAll(gossipSignerName, "/", ":") + ":" + serial
}

// syncBundles creates a bundle for each trusted CA, and deletes each
// bundle of the signer that names no trusted CA.
func (a *gossipAuthority) syncBundles(ctx context.Context, state caState) error {
	wanted := map[string]string{}
	for _, cert := range state.trusted() {
		wanted[bundleName(cert.SerialNumber.Text(16))] = string(encodeCerts([]*x509.Certificate{cert}))
	}
	held := map[string]bool{}
	var failures []error
	for _, bundle := range a.bundles() {
		if bundle.Spec.SignerName != gossipSignerName {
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
				Labels: map[string]string{gossipBundleLabelKey: gossipBundleLabelValue}},
			Spec: certificatesv1.ClusterTrustBundleSpec{SignerName: gossipSignerName, TrustBundle: wanted[name]},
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

// deleteMembers deletes every pod with an agent that this operator built
// and that was created at or before started, in every namespace, at once
// and without eviction: after a compromise the members can no longer
// gossip with each other, and plan 103's rollout would wait on each copy.
// A pod created after started has a certificate from the new CA. The
// creation time has a precision of one second, so a pod created in the
// second the procedure started is deleted too. It answers how many pods
// it deleted.
func (a *gossipAuthority) deleteMembers(ctx context.Context, started time.Time) (int, error) {
	seen := map[string]bool{}
	var failures []error
	for _, selector := range []string{catalogMemberSelector, progressMemberSelector} {
		list := &PodList{}
		err := a.client.WithContext(ctx).RequestJSON(http.MethodGet,
			"/api/v1/pods?labelSelector="+url.QueryEscape(selector), nil, list)
		if err != nil {
			return len(seen), err
		}
		for _, pod := range list.Items {
			key := pod.Metadata.Namespace + "/" + pod.Metadata.Name
			// A member from an older operator holds no certificate, so
			// it keeps running.
			if seen[key] || !isMemberPod(&pod) || gossipsInPlaintext(&pod) ||
				pod.Metadata.CreationTimestamp.After(started) {
				continue
			}
			seen[key] = true
			if err := DeletePod(ctx, a.client, pod.Metadata.Namespace, pod.Metadata.Name); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
				failures = append(failures, err)
			}
		}
	}
	return len(seen), errors.Join(failures...)
}
