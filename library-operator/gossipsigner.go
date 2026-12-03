//go:build !pod

package main

// The signer of the agents' gossip certificates (plan 104). The kubelet
// of a pod with a podCertificate projection makes the pod's key and sends
// a PodCertificateRequest for the signer name library.liken.sh/gossip.
// The request does not record who created it, so the admission policy
// (deploy/gossip-admission-policy.yaml) allows a request only from the
// node that runs the pod, and the signer checks the pod itself.
//
// Denied and Failed are final: the API server allows one status write,
// and the kubelet does not ask again. So the signer denies only a request
// for a pod that it has read from the API server and that does not
// qualify, and writes Failed only after it reads the request again and
// finds it still pending. It does not delete the pod after a refusal: a
// correct denial would repeat for each new pod, and a Failed from the
// signer's own fault, such as clock skew, would delete every member at
// once. The pod records the refusal, and a person deletes it once the
// cause is fixed.

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/url"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
)

// The reasons a request is denied or failed.
const (
	denyPodNotMember  = "PodNotMember"
	denyUnknownStore  = "UnknownStore"
	denyWrongNode     = "WrongNode"
	denyPodGone       = "PodGone"
	failSigningFailed = "SigningFailed"
)

// The Events the signer posts on the pod of a refused request.
const (
	reasonCertificateDenied = "GossipCertificateDenied"
	reasonCertificateFailed = "GossipCertificateFailed"
)

// requestOutcome is what the signer decided for one request.
type requestOutcome struct {
	// issue is true when the request qualifies.
	issue bool
	// wait is true when the pod is not bound to a node yet. The kubelet
	// sends a request only for a pod on its node, so such a request
	// stays pending: the decision belongs to the pod once it is bound.
	wait bool
	// reason and message are the denial's, when issue is false.
	reason  string
	message string
	store   gossipStore
}

// decideRequest checks one request against the pod it names. A nil pod is
// a pod the API server answered as absent.
func decideRequest(request *certificatesv1.PodCertificateRequest, pod *Pod) requestOutcome {
	deny := func(reason, message string) requestOutcome {
		return requestOutcome{reason: reason, message: message}
	}
	if pod == nil || pod.Metadata.UID != string(request.Spec.PodUID) || pod.Metadata.DeletionTimestamp != "" {
		return deny(denyPodGone, fmt.Sprintf("the pod %s with uid %s does not exist or is being deleted",
			request.Spec.PodName, request.Spec.PodUID))
	}
	if pod.Spec.NodeName == "" {
		return requestOutcome{wait: true}
	}
	if pod.Spec.NodeName != string(request.Spec.NodeName) {
		return deny(denyWrongNode, fmt.Sprintf("the pod runs on node %q, and the request names node %q",
			pod.Spec.NodeName, request.Spec.NodeName))
	}
	store := gossipStore(request.Spec.UnverifiedUserAnnotations[gossipStoreAnnotation])
	if store != gossipCatalogStore && store != gossipProgressStore || len(request.Spec.UnverifiedUserAnnotations) != 1 {
		return deny(denyUnknownStore, fmt.Sprintf("the request must name the store catalog or progress in the annotation %s, and no other annotation",
			gossipStoreAnnotation))
	}
	if pod.Metadata.Labels[gossipMemberLabel(store)] != memberLabelValue {
		return deny(denyPodNotMember, fmt.Sprintf("the pod does not carry the label %s=%s",
			gossipMemberLabel(store), memberLabelValue))
	}
	if !projectsStore(pod, store) {
		return deny(denyPodNotMember, fmt.Sprintf("the pod has no podCertificate volume for the %s store", store))
	}
	return requestOutcome{issue: true, store: store}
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

// requestSettled reports whether the request has its final condition.
func requestSettled(request *certificatesv1.PodCertificateRequest) bool {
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

// issuedLeaf is a signed leaf and the times the status records.
type issuedLeaf struct {
	chain          string
	notBefore      time.Time
	beginRefreshAt time.Time
	notAfter       time.Time
}

// leafLifetime is the lesser of the setting and the request's maximum.
func leafLifetime(request *certificatesv1.PodCertificateRequest, settings gossipSettings) time.Duration {
	lifetime := settings.leafLifetime
	if request.Spec.MaxExpirationSeconds != nil {
		lifetime = min(lifetime, time.Duration(*request.Spec.MaxExpirationSeconds)*time.Second)
	}
	return lifetime
}

// signLeaf signs the key of the request's CSR for the store's identity.
// The leaf has the client and the server usages, because each agent
// uses it in both directions. The signer returns the leaf alone, because
// each peer has the CA from its bundle, and an ML-DSA-87 CA would add
// about 7.6 KB to each handshake.
func signLeaf(request *certificatesv1.PodCertificateRequest, store gossipStore, ca *caPair,
	settings gossipSettings, now time.Time) (issuedLeaf, error) {
	csr, err := x509.ParseCertificateRequest(request.Spec.StubPKCS10Request)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("reading the request's CSR: %w", err)
	}
	identity, err := url.Parse(gossipIdentity(request.Namespace, store))
	if err != nil {
		return issuedLeaf{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return issuedLeaf{}, err
	}
	lifetime := leafLifetime(request, settings)
	notBefore := now.Add(-clockSkew).Truncate(time.Second)
	// A leaf ends no later than the CA that signs it, because a peer
	// refuses a chain whose CA has expired.
	notAfter := notBefore.Add(lifetime)
	if notAfter.After(ca.cert.NotAfter) {
		notAfter = ca.cert.NotAfter
		lifetime = notAfter.Sub(notBefore)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		URIs:         []*url.URL{identity},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, csr.PublicKey, ca.key)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("signing the leaf: %w", err)
	}
	return issuedLeaf{
		chain:          string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		notBefore:      notBefore,
		beginRefreshAt: notBefore.Add(lifetime * 2 / 3),
		notAfter:       notAfter,
	}, nil
}
