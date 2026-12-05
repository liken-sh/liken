//go:build !pod

package main

// The signer of the agents' gossip certificates (plan 104), on
// kubernetes/podcertificates. The kubelet of a pod with a podCertificate
// projection makes the pod's key and sends a PodCertificateRequest for
// the signer name library.liken.sh/gossip. The request does not record
// who created it, so the admission policy
// (deploy/gossip-admission-policy.yaml) allows a request only from the
// node that runs the pod. The package checks the pod's node, its
// ServiceAccount, and its projection, runs the CA, and writes each
// request's status. This file gives it what is library-operator's own:
// the store that each leaf names, the checks of a member, the records on
// the member pods that GossipSecured reads, the metrics, and the pods to
// delete after a compromise.
//
// The signer does not delete a pod after a refusal. A correct denial
// would repeat for each new pod, and a Failed from the signer's own
// fault, such as clock skew, would delete every member at once. The pod
// records the refusal, and a person deletes it once the cause is fixed.
//
// The signer authorizes a member by its label, its projection, and the
// store that its request names, and asks for no SubjectAccessReview.
// The members run as ServiceAccounts in the owners' namespaces, and no
// binding grants them the signer.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The CA's Secret in the operator's namespace, and the annotation that a
// person sets on it when the CA's key is compromised. The CA records the
// step of its rotation in annotations that start with
// gossipCAAnnotationPrefix, such as library.liken.sh/gossip-ca-step.
const (
	gossipCASecret           = "library-gossip-ca"
	gossipCAAnnotationPrefix = "library.liken.sh/gossip-ca-"
	caCompromisedAnnotation  = "library.liken.sh/compromised"
)

// The reasons of library-operator's own denials. The package denies a
// request for a pod that is gone, on another node, of another
// ServiceAccount, or with no projection of the signer.
const (
	denyPodNotMember = "PodNotMember"
	denyUnknownStore = "UnknownStore"
)

// gossipSigner is the package's signer, with what it has told the pass
// about the requests (gossipcatalog.go).
type gossipSigner struct {
	*podcertificates.Signer
	// isServed is set once the cluster has answered a list of the
	// requests, and isListed once it has answered with the list or with
	// an answer that it does not serve the kind.
	isServed atomic.Bool
	isListed atomic.Bool
	passWake chan<- struct{}
}

// served is part of gossipAuthorityFacts.
func (s *gossipSigner) served() bool { return s.isServed.Load() }

// listed is part of gossipAuthorityFacts.
func (s *gossipSigner) listed() bool { return s.isListed.Load() }

// markServed records the first successful list of the requests, and
// wakes the pass, which writes GossipSecured again.
func (s *gossipSigner) markServed() {
	s.isListed.Store(true)
	if !s.isServed.Swap(true) {
		poke(s.passWake)
	}
}

// markUnserved records that the cluster answered the list of the
// requests by saying that it does not serve them, and wakes the pass,
// which reports CertificatesUnavailable. The package reports no other
// failure of the list, because it says nothing about the cluster.
func (s *gossipSigner) markUnserved() {
	if !s.isListed.Swap(true) {
		poke(s.passWake)
	}
}

// newGossipSigner builds the signer. sources is empty in the process,
// where Watch sets it, and reads a test's maps in a test. cachedPod
// answers a member pod from the operator's watches. log receives the
// signer's lines.
func (o *operator) newGossipSigner(sources podcertificates.Sources, cachedPod func(namespace, name string) (*Pod, bool),
	log io.Writer) *gossipSigner {
	s := &gossipSigner{passWake: o.wake}
	s.Signer = podcertificates.New(podcertificates.Config{
		Client: o.client, Recorder: o.recorder, Log: log, Component: "library.liken.sh",
		SignerName: gossipSignerName,
		Namespace:  o.namespace, SecretName: gossipCASecret,
		CASubject:   "library.liken.sh gossip CA",
		BundleLabel: gossipBundleLabelKey, BundleLabelValue: gossipBundleLabelValue,
		AnnotationPrefix:     gossipCAAnnotationPrefix,
		CompromiseAnnotation: caCompromisedAnnotation,
		CAReasonPrefix:       "Gossip", CertificateReasonPrefix: "Gossip",
		Settings: o.gossip.certificates(),
		Sources:  sources,
		CachedPod: func(namespace, name string) (*corev1.Pod, bool) {
			pod, found := cachedPod(namespace, name)
			if !found {
				return nil, false
			}
			// A pod that does not convert is read from the API server.
			converted, err := convertPod[corev1.Pod](pod)
			return converted, err == nil
		},
		Decide: decideRequest,
		Reports: podcertificates.Reports{
			Issued: func(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, leaf podcertificates.Issued) {
				o.recordIssued(request, pod, leaf, log)
			},
			Refused: func(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, conditionType, reason, _ string) {
				o.recordRefused(request, pod, conditionType, reason, log)
			},
			RequestsListed:   s.markServed,
			RequestsUnserved: s.markUnserved,
			CA: func(issuing *podcertificates.CA, step string) {
				o.metrics.observeCA(issuing.Certificate.NotAfter, step)
			},
		},
		Compromised: func(ctx context.Context, _ events.ObjectReference, started time.Time) (string, error) {
			deleted, err := o.deleteMembers(ctx, started)
			if err != nil {
				return "", fmt.Errorf("deleting the gossip members: %w", err)
			}
			return fmt.Sprintf("Deleted %d pods with an agent", deleted), nil
		},
	})
	return s
}

// decideRequest checks a member's request after the package's checks:
// the request names one store, and the pod is a member of that store
// with a projection for it. The leaf names the store and the namespace
// and has no common name, and it has the client and the server usages,
// because each agent uses it in both directions.
func decideRequest(_ context.Context, request *certificatesv1.PodCertificateRequest, served *corev1.Pod) podcertificates.Decision {
	pod, err := convertPod[Pod](served)
	if err != nil {
		return podcertificates.Retry(fmt.Errorf("reading the pod: %w", err))
	}
	store := gossipStore(request.Spec.UnverifiedUserAnnotations[gossipStoreAnnotation])
	if store != gossipCatalogStore && store != gossipProgressStore || len(request.Spec.UnverifiedUserAnnotations) != 1 {
		return podcertificates.Deny(denyUnknownStore, fmt.Sprintf("The request must name the store catalog or progress in the annotation %s, and no other annotation",
			gossipStoreAnnotation))
	}
	if pod.Metadata.Labels[gossipMemberLabel(store)] != memberLabelValue {
		return podcertificates.Deny(denyPodNotMember, fmt.Sprintf("The pod does not have the label %s=%s",
			gossipMemberLabel(store), memberLabelValue))
	}
	if !projectsStore(pod, store) {
		return podcertificates.Deny(denyPodNotMember, fmt.Sprintf("The pod has no podCertificate volume for the %s store", store))
	}
	return podcertificates.Issue(podcertificates.Leaf{
		URI:          gossipIdentity(request.Namespace, store),
		ExtKeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	})
}

// convertPod reads a pod as another type of pod, through its JSON. The
// package reads a corev1.Pod, and this operator reads its own Pod, which
// has the fields that the operator writes and checks.
func convertPod[T any](pod any) (*T, error) {
	body, err := json.Marshal(pod)
	if err != nil {
		return nil, err
	}
	converted := new(T)
	return converted, json.Unmarshal(body, converted)
}

// recordIssued counts the leaf, and records its times on the pod. The
// pass reads when each member's certificate expires from the pod, so the
// fact survives a restart of the operator. The same write clears a
// refusal that the pod recorded for the store. A failed write costs the
// condition that fact until the next refresh, and the certificate is
// still valid.
func (o *operator) recordIssued(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod, leaf podcertificates.Issued, log io.Writer) {
	o.metrics.countRequest(outcomeIssued, "")
	store := gossipStore(request.Spec.UnverifiedUserAnnotations[gossipStoreAnnotation])
	err := o.recordPod(pod, map[string]any{
		notBeforeAnnotation(store): leaf.NotBefore.UTC().Format(time.RFC3339),
		notAfterAnnotation(store):  leaf.NotAfter.UTC().Format(time.RFC3339),
		refusedAnnotation(store):   nil,
	})
	if err != nil {
		fmt.Fprintf(log, "library.liken.sh: recording the certificate of %s/%s on the pod: %v\n",
			request.Namespace, request.Spec.PodName, err)
	}
}

// recordRefused counts the refusal, and records it on a member pod for
// GossipSecured, then wakes the pass. A WrongNode denial is not
// recorded, because another node sent that request, and the pod's own
// certificate is not affected. A refusal is recorded only on the pod
// that the request names by its UID. A pod of the same name with another
// UID replaced that pod, and its own request can still be issued.
func (o *operator) recordRefused(request *certificatesv1.PodCertificateRequest, served *corev1.Pod, conditionType, reason string, log io.Writer) {
	outcome := outcomeDenied
	if conditionType == certificatesv1.PodCertificateRequestConditionTypeFailed {
		outcome = outcomeFailed
	}
	o.metrics.countRequest(outcome, reason)
	if served == nil || served.UID != request.Spec.PodUID || reason == podcertificates.DenyWrongNode {
		return
	}
	pod, err := convertPod[Pod](served)
	store := gossipStore(request.Spec.UnverifiedUserAnnotations[gossipStoreAnnotation])
	if err != nil || !isMemberPod(pod) || store != gossipCatalogStore && store != gossipProgressStore {
		return
	}
	err = o.recordPod(served, map[string]any{refusedAnnotation(store): reason + " " + time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		fmt.Fprintf(log, "library.liken.sh: recording the refused certificate on the pod %s/%s: %v\n",
			served.Namespace, served.Name, err)
	}
	poke(o.wake)
}

// recordPod sets the annotations on the pod with a merge patch, and
// removes each one whose value is nil. A pod that is gone needs no
// record. The package calls the reports with no context, so the write
// has the bound of a pass.
func (o *operator) recordPod(pod *corev1.Pod, annotations map[string]any) error {
	// A map of strings and nils always encodes.
	body, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": annotations}})
	ctx, cancel := context.WithTimeout(context.Background(), passTimeout)
	defer cancel()
	err := o.client.WithContext(ctx).Request(http.MethodPatch, podsPath(pod.Namespace)+"/"+pod.Name,
		mergePatchType, body, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// The values of the name label on the pods with an agent that this
// operator builds: a durable copy of each store, a worker Job's pod, and
// a screen.
var builtMemberNames = map[string]bool{
	catalogLabelValue: true, progressLabelValue: true, workerLabelValue: true, screenLabelValue: true,
}

// isMemberPod reports whether this operator built the pod as a member of
// either store. The signer records a refusal, and the compromise
// procedure deletes a pod, only on such a pod, because the operator
// writes to no pod that it did not build.
func isMemberPod(pod *Pod) bool {
	return pod != nil && builtMemberNames[pod.Metadata.Labels[scannerLabelKey]] &&
		(pod.Metadata.Labels[memberLabelKey] == memberLabelValue ||
			pod.Metadata.Labels[progressMemberLabelKey] == progressMemberLabelValue)
}

// deleteMembers deletes every pod with an agent that this operator built
// and that was created at or before started, in every namespace, at once
// and without eviction. After a compromise the members can no longer
// gossip with each other, and plan 103's rollout would wait on each copy.
// A pod created after started has a certificate from the new CA. The
// creation time has a precision of one second, so a pod created in the
// second the procedure started is deleted too. It answers how many pods
// it deleted.
func (o *operator) deleteMembers(ctx context.Context, started time.Time) (int, error) {
	seen := map[string]bool{}
	var failures []error
	for _, selector := range []string{catalogMemberSelector, progressMemberSelector} {
		list := &PodList{}
		err := o.client.WithContext(ctx).RequestJSON(http.MethodGet,
			"/api/v1/pods?labelSelector="+url.QueryEscape(selector), nil, list)
		if err != nil {
			return len(seen), err
		}
		for _, pod := range list.Items {
			key := pod.Metadata.Namespace + "/" + pod.Metadata.Name
			// A member from an older operator has no certificate, so it
			// keeps running.
			if seen[key] || !isMemberPod(&pod) || gossipsInPlaintext(&pod) ||
				pod.Metadata.CreationTimestamp.After(started) {
				continue
			}
			seen[key] = true
			if err := DeletePod(ctx, o.client, pod.Metadata.Namespace, pod.Metadata.Name); err != nil && !errors.Is(err, apiclient.ErrNotFound) {
				failures = append(failures, err)
			}
		}
	}
	return len(seen), errors.Join(failures...)
}
