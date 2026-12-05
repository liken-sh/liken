// Package podcertificatestest gives a test the files and the objects
// that a signer and the kubelet make, without a signer: a CA, the
// credential bundle that the kubelet writes for a pod, the trust bundle
// of a clusterTrustBundle projection, and the PodCertificateRequest that
// the kubelet sends. So a component's test makes a mutual TLS handshake
// with real leaves, and a signer's test answers real requests.
//
// The leaves come from podcertificates.Authority.Sign, so they have the
// form of the leaves that a signer issues.
package podcertificatestest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// CA is a CA of a test's own.
type CA struct {
	*podcertificates.Authority
}

// NewCA mints a CA of the key type, podcertificates.MLDSA87 or
// podcertificates.ECDSAP384, that lasts 90 days from now.
func NewCA(t testing.TB, keyType string) *CA {
	t.Helper()
	ca, err := podcertificates.MintCA(keyType, "test CA", 2160*time.Hour, time.Now())
	if err != nil {
		t.Fatalf("minting the %s CA: %v", keyType, err)
	}
	return &CA{&podcertificates.Authority{Issuing: ca, Trusted: []*x509.Certificate{ca.Certificate}}}
}

// Credentials is the credential bundle that the kubelet writes for a
// podCertificate projection: a new P-384 key, then the leaf that the CA
// signed for it, for 7 days.
func (c *CA) Credentials(t testing.TB, leaf podcertificates.Leaf) []byte {
	t.Helper()
	key := newKey()
	issued, err := c.Sign(key.Public(), leaf, 168*time.Hour, time.Now())
	if err != nil {
		t.Fatalf("signing the leaf: %v", err)
	}
	// MarshalPKCS8PrivateKey encodes every ECDSA key.
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	return append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), issued.PEM...)
}

// Trust is the trust bundle of a clusterTrustBundle projection of the
// CA.
func (c *CA) Trust() []byte {
	return podcertificates.EncodeCertificates(c.Trusted...)
}

// WriteCredentials writes Credentials into a file of a new temporary
// directory, and answers its path.
func (c *CA) WriteCredentials(t testing.TB, leaf podcertificates.Leaf) string {
	t.Helper()
	return writeFile(t, "credentials.pem", c.Credentials(t, leaf))
}

// WriteTrust writes Trust into a file of a new temporary directory, and
// answers its path.
func (c *CA) WriteTrust(t testing.TB) string {
	t.Helper()
	return writeFile(t, "ca.pem", c.Trust())
}

// newKey makes a P-384 key. GenerateKey fails only when its random
// source fails, and crypto/rand.Reader does not return an error.
func newKey() *ecdsa.PrivateKey {
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	return key
}

func writeFile(t testing.TB, name string, contents []byte) string {
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
	return path
}

// Pod is a pod bound to node-1 that runs as the ServiceAccount, with a
// podCertificate projection of the signer, as the API server serves it.
func Pod(namespace, name, serviceAccount, signerName string) *corev1.Pod {
	return &corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(name + "-uid")},
		Spec: corev1.PodSpec{
			NodeName:           "node-1",
			ServiceAccountName: serviceAccount,
			Volumes: []corev1.Volume{{Name: "certificate", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{PodCertificate: &corev1.PodCertificateProjection{
					SignerName: signerName, KeyType: "ECDSAP384", CredentialBundlePath: "credentials.pem",
				}}},
			}}}},
		},
	}
}

// Request is the request that the kubelet of the pod's node sends for
// the pod's projection of the signer, with a stub CSR for a new P-384
// key, named <pod>-<signer's last path segment>.
func Request(pod *corev1.Pod, signerName string) *certificatesv1.PodCertificateRequest {
	// CreateCertificateRequest fails only for a key that cannot sign.
	csr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, newKey())
	return &certificatesv1.PodCertificateRequest{
		TypeMeta:   metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "PodCertificateRequest"},
		ObjectMeta: metav1.ObjectMeta{Namespace: pod.Namespace, Name: pod.Name + "-" + filepath.Base(signerName)},
		Spec: certificatesv1.PodCertificateRequestSpec{
			SignerName:         signerName,
			PodName:            pod.Name,
			PodUID:             pod.UID,
			ServiceAccountName: pod.Spec.ServiceAccountName,
			NodeName:           types.NodeName(pod.Spec.NodeName),
			StubPKCS10Request:  csr,
		},
	}
}
