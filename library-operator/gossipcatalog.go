package main

// The condition GossipSecured on a Catalog (plan 104). Every member of a
// namespace's stores gossips over mutual TLS, so a member gossips only
// once the signer has issued its certificate. The condition says whether
// every member has one, and when one does not, the first reason that
// applies.

import (
	"fmt"
	"strings"
	"time"
)

// The condition and its reasons, in the order the pass chooses them.
const (
	catalogConditionGossipSecured       = "GossipSecured"
	gossipReasonMutualTLS               = "MutualTLS"
	gossipReasonCertificatesUnavailable = "CertificatesUnavailable"
	gossipReasonCertificateDenied       = "CertificateDenied"
	gossipReasonCertificatePending      = "CertificatePending"
	gossipReasonPlaintextMember         = "PlaintextMember"
)

// How long a member may wait for its certificate before the condition
// names it. The kubelet's mount retries back off to 2 minutes, so a
// shorter wait would name a pod that is about to start.
const certificateWait = 2 * time.Minute

// gossipAuthorityFacts are what the signer tells the pass. The process
// builds them in gossipauthority.go, and a nil value means no signer
// runs, which the pass treats as a cluster that serves no
// PodCertificateRequests.
type gossipAuthorityFacts interface {
	// served reports whether the signer has listed the requests once.
	served() bool
	// listed reports whether the cluster has answered the signer's list
	// of the requests: with the list, or with an answer that it does not
	// serve the kind.
	listed() bool
}

// gossipKnown reports whether the pass knows whether the cluster serves
// certificates. Until the signer's first list is answered it does not,
// so the pass keeps the condition it last wrote, and a restart of the
// operator posts no Event for a condition that did not change.
func (o *operator) gossipKnown() bool {
	return o.authority == nil || o.authority.listed()
}

// certificatesServed reports whether the signer runs and has read the
// requests once.
func (o *operator) certificatesServed() bool {
	return o.authority != nil && o.authority.served()
}

// gossipCondition is GossipSecured for one namespace. The reasons are
// checked in the order a person acts on them: a cluster with no
// certificates first, because no member can gossip without one. It also
// answers the next time the condition changes with no event, when a
// pod's wait for its certificate passes certificateWait or a certificate
// comes near its end, so the pass wakes then, or zero.
func (o *operator) gossipCondition(catalog *NamespaceCatalog, members []Pod, now time.Time) (Condition, time.Time) {
	namespace := catalog.Metadata.Namespace
	condition := Condition{
		Type:               catalogConditionGossipSecured,
		Status:             ConditionFalse,
		ObservedGeneration: catalog.Metadata.Generation,
	}
	pending, waiting, waitDue := waitingForCertificate(namespace, members, now)
	expiring, expiryDue := expiringIn(namespace, members, now)
	due := waitDue
	if !expiryDue.IsZero() && (due.IsZero() || expiryDue.Before(due)) {
		due = expiryDue
	}
	refused := refusedIn(namespace, members)
	plaintext := plaintextIn(namespace, members)
	switch {
	case !o.certificatesServed():
		condition.Reason = gossipReasonCertificatesUnavailable
		condition.Message = "the cluster does not serve podcertificaterequests, so no member gets a gossip certificate and each new member waits for one"
	case refused != "":
		condition.Reason = gossipReasonCertificateDenied
		condition.Message = refused
	case waiting:
		condition.Reason = gossipReasonCertificatePending
		condition.Message = pending
	case expiring != "":
		condition.Reason = gossipReasonCertificatePending
		condition.Message = expiring
	case plaintext != "":
		condition.Reason = gossipReasonPlaintextMember
		condition.Message = plaintext
	default:
		condition.Status = ConditionTrue
		condition.Reason = gossipReasonMutualTLS
		condition.Message = "every member gossips over mutual TLS"
	}
	return condition, due
}

// plaintextIn names the first running member of the namespace that has
// no certificate volume, or is empty. An operator from before plan 104
// built it, and the pass replaces it unless it is the pod of a Job,
// which runs to its end.
func plaintextIn(namespace string, members []Pod) string {
	for index := range members {
		pod := &members[index]
		if pod.Metadata.Namespace != namespace || pod.Status.Phase == podSucceeded || pod.Status.Phase == podFailed {
			continue
		}
		if gossipsInPlaintext(pod) {
			return fmt.Sprintf("pod %s gossips in plaintext, because an older operator built it, so no member that has a certificate accepts its gossip", pod.Metadata.Name)
		}
	}
	return ""
}

// refusedIn names the first member of the namespace whose certificate
// the signer refused, from the annotation the signer records on the pod,
// or is empty.
func refusedIn(namespace string, members []Pod) string {
	for index := range members {
		pod := &members[index]
		if pod.Metadata.Namespace != namespace {
			continue
		}
		for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
			if value := pod.Metadata.Annotations[refusedAnnotation(store)]; value != "" {
				reason, at, _ := strings.Cut(value, " ")
				return fmt.Sprintf("the signer refused the %s certificate of pod %s at %s: %s; fix the cause and delete the pod",
					store, pod.Metadata.Name, at, reason)
			}
		}
	}
	return ""
}

// expiringIn names the first member of the namespace whose certificate
// expires in less than a sixth of its lifetime, from the annotations the
// signer writes on the pod when it issues. The kubelet starts to refresh
// at two thirds, so a certificate this near its end was not refreshed.
// The lifetime is the leaf's own, from its notBefore to its notAfter. It also
// answers the earliest time a certificate that is not near its end yet
// comes near it, or zero.
func expiringIn(namespace string, members []Pod, now time.Time) (string, time.Time) {
	var due time.Time
	for index := range members {
		pod := &members[index]
		if pod.Metadata.Namespace != namespace {
			continue
		}
		for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
			notAfter, err := time.Parse(time.RFC3339, pod.Metadata.Annotations[notAfterAnnotation(store)])
			if err != nil {
				continue
			}
			notBefore, err := time.Parse(time.RFC3339, pod.Metadata.Annotations[notBeforeAnnotation(store)])
			if err != nil {
				continue
			}
			near := notAfter.Add(-notAfter.Sub(notBefore) / 6)
			if now.After(near) {
				return fmt.Sprintf("the %s certificate of pod %s expires in less than a sixth of its lifetime", store, pod.Metadata.Name), time.Time{}
			}
			if due.IsZero() || near.Before(due) {
				due = near
			}
		}
	}
	return "", due
}

// waitingForCertificate names the first member that has waited longer
// than the kubelet's longest wait for a certificate: a Pending pod with a
// certificate volume of a store for which the signer has issued none.
// Such a pod waits in ContainerCreating for that volume. It also answers
// the earliest time a member that waits now passes that wait, or zero.
func waitingForCertificate(namespace string, members []Pod, now time.Time) (string, bool, time.Time) {
	var due time.Time
	for index := range members {
		pod := &members[index]
		if pod.Metadata.Namespace != namespace {
			continue
		}
		if pod.Status.Phase != podPending || pod.Spec.NodeName == "" || !lacksCertificate(pod) {
			continue
		}
		passes := pod.Metadata.CreationTimestamp.Add(certificateWait)
		if now.After(passes) {
			return fmt.Sprintf("pod %s has waited more than %s for its certificate", pod.Metadata.Name, certificateWait), true, time.Time{}
		}
		if due.IsZero() || passes.Before(due) {
			due = passes
		}
	}
	return "", false, due
}

// lacksCertificate reports whether the pod has a certificate volume of a
// store for which the signer has issued no certificate.
func lacksCertificate(pod *Pod) bool {
	for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
		if projectsStore(pod, store) && pod.Metadata.Annotations[notAfterAnnotation(store)] == "" {
			return true
		}
	}
	return false
}
