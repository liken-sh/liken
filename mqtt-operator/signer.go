package main

// The signer of client certificates. The kubelet of a pod with a
// podCertificate projection for mqtt.liken.sh/client makes the pod's key
// and sends a PodCertificateRequest. The request names the pod, its UID,
// its node, and its ServiceAccount. It does not record who created it,
// so the admission policy (deploy/admission-policy.yaml) allows a request
// for this signer only from the kubelet of the node it names, and the
// signer checks the request against the pod that the API server serves.
//
// A pod gets a certificate only when its ServiceAccount may use the
// signer: the operator asks the API server with a SubjectAccessReview,
// so a RoleBinding or a ClusterRoleBinding to the ClusterRole mqtt-client
// decides it. The certificate names the pod's namespace and
// ServiceAccount, and nothing else, so a broker's access rules can name
// a client by its ServiceAccount.
//
// Denied and Failed are final: the API server allows one status write,
// and the kubelet does not ask again. So the signer denies only a request
// for a pod that it has read from the API server, and writes Failed only
// after it reads the request again and finds it still pending.

import (
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net/url"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// signerName is the signer that each projection names and the operator
// signs for.
const signerName = mqtt.SignerName

// The label that each ClusterTrustBundle of the signer carries, which
// each trust projection selects on. A projection that names a signer
// selects nothing without a selector.
const (
	bundleLabel      = "mqtt.liken.sh/client-ca"
	bundleLabelValue = "true"
)

// The reasons a request is denied or failed.
const (
	denyPodGone             = "PodGone"
	denyWrongNode           = "WrongNode"
	denyWrongServiceAccount = "WrongServiceAccount"
	denyNoProjection        = "NoProjection"
	denyNotPermitted        = "NotPermitted"
	failSigningFailed       = "SigningFailed"
)

// The Events the signer posts on the pod of a refused request.
const (
	reasonCertificateDenied = "MQTTCertificateDenied"
	reasonCertificateFailed = "MQTTCertificateFailed"
)

// identity is the URI SAN of a client's certificate.
func identity(namespace, serviceAccount string) string {
	return "spiffe://mqtt.liken.sh/ns/" + namespace + "/sa/" + serviceAccount
}

// commonName is the subject of a client's certificate. Mosquitto names a
// client on its mutual TLS listener by this name, in the form the API
// server gives a ServiceAccount's user.
func commonName(namespace, serviceAccount string) string {
	return "system:serviceaccount:" + namespace + ":" + serviceAccount
}

// requestOutcome is what the signer decided from the pod alone.
type requestOutcome struct {
	// check is true when the pod qualifies, and the signer asks the API
	// server whether its ServiceAccount may use the signer.
	check bool
	// wait is true when the pod is not bound to a node yet. The kubelet
	// sends a request only for a pod on its node, so such a request
	// stays pending.
	wait bool
	// reason and message are the denial's.
	reason  string
	message string
}

// decideRequest checks one request against the pod it names. A nil pod
// is a pod the API server answered as absent.
func decideRequest(request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) requestOutcome {
	deny := func(reason, message string) requestOutcome {
		return requestOutcome{reason: reason, message: message}
	}
	if pod == nil || pod.UID != request.Spec.PodUID || pod.DeletionTimestamp != nil {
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
	if podServiceAccount(pod) != request.Spec.ServiceAccountName {
		return deny(denyWrongServiceAccount, fmt.Sprintf("the pod runs as the ServiceAccount %q, and the request names %q",
			podServiceAccount(pod), request.Spec.ServiceAccountName))
	}
	if !projectsSigner(pod) {
		return deny(denyNoProjection, "the pod has no podCertificate volume for the signer "+signerName)
	}
	return requestOutcome{check: true}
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
// of this signer. The kubelet sends a request only for such a
// projection, so a request for a pod without one came from somewhere
// else.
func projectsSigner(pod *corev1.Pod) bool {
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

// claimedBroker is the name of the Broker whose pod the pod says it
// is: the pod carries the Broker's label and runs as the
// ServiceAccount of the Broker's name. It is empty for any other pod. A
// pod can set any label, so the signer gives the pod the broker's names
// only after it checks that the ServiceAccount is the one that the
// operator created for the Broker (authority.serverNames). Any
// principal that can create a pod with that ServiceAccount in the
// namespace could also read the namespace's Secrets, so the namespace
// is the boundary of this trust, as it is for every ServiceAccount.
func claimedBroker(pod *corev1.Pod) string {
	name := pod.Labels[brokerLabel]
	if name == "" || podServiceAccount(pod) != name {
		return ""
	}
	return name
}

// brokerServerNames are the DNS names of the Service of a managed
// Broker, so clients can check the broker's certificate against the
// address they dial.
func brokerServerNames(namespace, name string) []string {
	service := name + "." + namespace
	return []string{name, service, service + ".svc", service + ".svc.cluster.local"}
}

// issuedLeaf is a signed certificate and the times the status records.
type issuedLeaf struct {
	chain          string
	der            []byte
	notBefore      time.Time
	beginRefreshAt time.Time
	notAfter       time.Time
}

// leafLifetime is the lesser of the setting and the request's maximum.
func leafLifetime(request *certificatesv1.PodCertificateRequest, s settings) time.Duration {
	lifetime := s.leafLifetime
	if request.Spec.MaxExpirationSeconds != nil {
		lifetime = min(lifetime, time.Duration(*request.Spec.MaxExpirationSeconds)*time.Second)
	}
	return lifetime
}

// signLeaf signs the key of the request's CSR for the pod's identity.
func signLeaf(request *certificatesv1.PodCertificateRequest, dnsNames []string, ca *caPair, s settings, now time.Time) (issuedLeaf, error) {
	csr, err := x509.ParseCertificateRequest(request.Spec.StubPKCS10Request)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("reading the request's CSR: %w", err)
	}
	return signCertificate(csr.PublicKey, request.Namespace, request.Spec.ServiceAccountName, dnsNames, leafLifetime(request, s), ca, now)
}

// signCertificate signs a key for the identity of a ServiceAccount. A
// certificate with DNS names is a broker's, and has the server usage as
// well. The signer returns the certificate alone, because each peer has
// the CA from its bundle.
func signCertificate(publicKey any, namespace, serviceAccount string, dnsNames []string, lifetime time.Duration, ca *caPair, now time.Time) (issuedLeaf, error) {
	uri, err := url.Parse(identity(namespace, serviceAccount))
	if err != nil {
		return issuedLeaf{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return issuedLeaf{}, err
	}
	notBefore := now.Add(-clockSkew).Truncate(time.Second)
	// A certificate ends no later than the CA that signs it, because a
	// peer refuses a chain whose CA has expired.
	notAfter := notBefore.Add(lifetime)
	if notAfter.After(ca.cert.NotAfter) {
		notAfter = ca.cert.NotAfter
		lifetime = notAfter.Sub(notBefore)
	}
	usages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if len(dnsNames) > 0 {
		usages = append(usages, x509.ExtKeyUsageServerAuth)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName(namespace, serviceAccount)},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		URIs:         []*url.URL{uri},
		DNSNames:     dnsNames,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  usages,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, publicKey, ca.key)
	if err != nil {
		return issuedLeaf{}, fmt.Errorf("signing the certificate: %w", err)
	}
	return issuedLeaf{
		chain:          string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		der:            der,
		notBefore:      notBefore,
		beginRefreshAt: notBefore.Add(lifetime * 2 / 3),
		notAfter:       notAfter,
	}, nil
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
