package main

// How a Catalog chooses its namespace's gossip mode, and how the pass
// reports it (plan 104). The Catalog's spec.gossip.mode is the mode the
// namespace switches to, and status.gossip.mode is the mode its members
// run. The condition GossipSecured says whether every member runs
// MutualTLS, and when one does not, the first reason that applies.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// CatalogGossip is the mode a person chooses: MutualTLS, the default, or
// Plaintext.
type CatalogGossip struct {
	Mode gossipMode `json:"mode,omitempty"`
}

// CatalogGossipStatus is the mode the members run: Plaintext, MutualTLS,
// or Permissive while they differ.
type CatalogGossipStatus struct {
	Mode gossipMode `json:"mode"`
}

// The condition and its reasons, in the order the pass chooses them.
const (
	catalogConditionGossipSecured       = "GossipSecured"
	gossipReasonMutualTLS               = "MutualTLS"
	gossipReasonCertificatesUnavailable = "CertificatesUnavailable"
	gossipReasonCertificateDenied       = "CertificateDenied"
	gossipReasonCertificatePending      = "CertificatePending"
	gossipReasonSwitching               = "Switching"
	gossipReasonPlaintext               = "Plaintext"
)

// How long a member in a mode with TLS may wait for its certificate
// before the condition names it. The kubelet's mount retries back off to
// 2 minutes, so a shorter wait would name a pod that is about to start.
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

// gossipTarget is the mode a namespace switches to: its Catalog's
// choice, or the operator's default for a namespace with no single
// Catalog.
func (o *operator) gossipTarget(catalog *NamespaceCatalog) gossipMode {
	if catalog != nil && catalog.Spec.Gossip.Mode != "" {
		return catalog.Spec.Gossip.Mode
	}
	if catalog != nil {
		return gossipMutualTLS
	}
	return o.gossip.defaultMode
}

// gossipPlanned reports whether the pass has a plan of every namespace's
// gossip mode. It has none before it has read every member, or before the
// cluster has said whether it serves certificates. A pod built then could
// run the wrong mode, and a namespace's condition would say that no
// certificates are served until the first list, so the pass builds no
// pod with an agent and writes no Catalog status until it has a plan.
func (o *operator) gossipPlanned() bool {
	return o.gossipPlans != nil && (o.authority == nil || o.authority.listed())
}

// certificatesServed reports whether the signer runs and has read the
// requests once.
func (o *operator) certificatesServed() bool {
	return o.authority != nil && o.authority.served()
}

// planGossipModes derives the plan of every namespace that has a member
// or a Catalog, from the members the pass read.
func (o *operator) planGossipModes(byNamespace map[string][]*NamespaceCatalog, members []Pod) {
	grouped := map[string][]Pod{}
	seen := map[string]bool{}
	for _, pod := range members {
		key := libraryKey(pod.Metadata.Namespace, pod.Metadata.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		grouped[pod.Metadata.Namespace] = append(grouped[pod.Metadata.Namespace], pod)
	}
	namespaces := map[string]bool{}
	for namespace := range grouped {
		namespaces[namespace] = true
	}
	for namespace := range byNamespace {
		namespaces[namespace] = true
	}
	plans := map[string]gossipPlan{}
	for _, namespace := range slices.Sorted(maps.Keys(namespaces)) {
		target := o.gossipTarget(singleCatalog(byNamespace[namespace]).catalog)
		plans[namespace] = o.planNamespace(target, grouped[namespace])
	}
	o.gossipPlans = plans
}

// planNamespace is the plan of one namespace. While the cluster serves no
// PodCertificateRequests, a namespace with no member in a mode with TLS,
// a new namespace included, stays in plaintext, because a pod in a mode
// with TLS would wait for a certificate that nothing issues. A namespace
// that has started a switch continues it, because a failed list must
// never move a namespace back.
func (o *operator) planNamespace(target gossipMode, members []Pod) gossipPlan {
	plan := planGossip(target, members)
	if !o.certificatesServed() && !plan.tlsMembers {
		plan = planGossip(gossipPlaintext, members)
		plan.target = target
	}
	return plan
}

// gossipModeFor is the mode a pod this pass builds in the namespace
// runs: a durable copy takes the copies' mode, and every other pod the
// others' mode. A namespace the pass has no plan for has no member yet,
// so it takes its target at once, or plaintext while no signer runs.
func (o *operator) gossipModeFor(namespace string, durableCopy bool) gossipMode {
	plan, found := o.gossipPlans[namespace]
	if !found {
		if !o.certificatesServed() {
			return gossipPlaintext
		}
		return o.gossip.defaultMode
	}
	if durableCopy {
		return plan.copies
	}
	return plan.others
}

// applyGossipFor gives a pod the mode the namespace's plan names for it.
func (o *operator) applyGossipFor(namespace string, meta *ObjectMeta, spec *PodSpec, durableCopy bool) {
	applyGossip(namespace, meta, spec, o.gossipModeFor(namespace, durableCopy), o.gossip)
}

// gossipCondition is GossipSecured for one namespace. The reasons are
// checked in the order a person acts on them: a cluster with no
// certificates first, because nothing else can succeed without them. It
// also answers the next time the condition changes with no event, when
// a pod's wait for its certificate passes certificateWait or a
// certificate comes near its end, so the pass wakes then, or zero.
func (o *operator) gossipCondition(catalog *NamespaceCatalog, members []Pod, now time.Time) (Condition, *CatalogGossipStatus, time.Time) {
	namespace := catalog.Metadata.Namespace
	plan, found := o.gossipPlans[namespace]
	if !found {
		plan = o.planNamespace(o.gossipTarget(catalog), nil)
	}
	condition := Condition{
		Type:               catalogConditionGossipSecured,
		Status:             ConditionFalse,
		ObservedGeneration: catalog.Metadata.Generation,
	}
	status := &CatalogGossipStatus{Mode: plan.status}
	pending, waiting, waitDue := waitingForCertificate(namespace, members, now)
	expiring, expiryDue := expiringIn(namespace, members, now)
	due := waitDue
	if !expiryDue.IsZero() && (due.IsZero() || expiryDue.Before(due)) {
		due = expiryDue
	}
	refused := refusedIn(namespace, members)
	switch {
	case plan.target == gossipMutualTLS && !o.certificatesServed():
		condition.Reason = gossipReasonCertificatesUnavailable
		condition.Message = "the cluster does not serve podcertificaterequests, so the namespace gossips in plaintext"
	case refused != "":
		condition.Reason = gossipReasonCertificateDenied
		condition.Message = refused
	case waiting:
		condition.Reason = gossipReasonCertificatePending
		condition.Message = pending
	case expiring != "":
		condition.Reason = gossipReasonCertificatePending
		condition.Message = expiring
	case plan.step != 0:
		condition.Reason = gossipReasonSwitching
		condition.Message = plan.describe()
	case plan.target == gossipPlaintext:
		condition.Reason = gossipReasonPlaintext
		condition.Message = "the Catalog sets spec.gossip.mode to Plaintext"
	default:
		condition.Status = ConditionTrue
		condition.Reason = gossipReasonMutualTLS
		condition.Message = "every member gossips over mutual TLS"
	}
	return condition, status, due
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

// waitingForCertificate names the first member in a mode with TLS that
// has waited longer than the kubelet's longest wait for a certificate:
// a Pending pod with a certificate volume of a store for which the
// signer has issued none. Such a pod waits in ContainerCreating for that
// volume. It also answers
// the earliest time a member that waits now passes that wait, or zero.
func waitingForCertificate(namespace string, members []Pod, now time.Time) (string, bool, time.Time) {
	var due time.Time
	for index := range members {
		pod := &members[index]
		if pod.Metadata.Namespace != namespace || podGossipMode(pod) == gossipPlaintext {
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
