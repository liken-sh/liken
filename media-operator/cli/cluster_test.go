package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestImageTag(t *testing.T) {
	cases := []struct {
		image string
		tag   string
	}{
		{"ghcr.io/liken-sh/media-operator:2026.09.03-007", "2026.09.03-007"},
		{"ghcr.io/liken-sh/media-operator", ""},
		{"ghcr.io/liken-sh/media-operator@sha256:abcd", ""},
		{"localhost:5000/media-operator:dev", "dev"},
		{"localhost:5000/media-operator", ""},
	}
	for _, tc := range cases {
		t.Run(tc.image, func(t *testing.T) {
			if got := imageTag(tc.image); got != tc.tag {
				t.Fatalf("imageTag(%q) = %q, want %q", tc.image, got, tc.tag)
			}
		})
	}
}

func labeledDeployment(image string) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "media-operator",
			Namespace: operatorNamespace,
			Labels:    map[string]string{pluginLabel: pluginDomain},
		},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "operator", Image: image}},
				},
			},
		},
	}
}

func TestOperatorVersionReadsTheImageTag(t *testing.T) {
	clientset := fake.NewSimpleClientset(labeledDeployment("ghcr.io/liken-sh/media-operator:2026.09.03-007"))
	got, err := operatorVersion(context.Background(), clientset)
	if err != nil {
		t.Fatalf("reading the operator version: %v", err)
	}
	if got != "2026.09.03-007" {
		t.Fatalf("operatorVersion = %q, want 2026.09.03-007", got)
	}
}

func TestOperatorVersionWithoutADeployment(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	if _, err := operatorVersion(context.Background(), clientset); err == nil {
		t.Fatal("operatorVersion returned no error with no labeled Deployment")
	}
}

func caPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating a certificate: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func bundle(name, signer, trust string) *certificatesv1.ClusterTrustBundle {
	return &certificatesv1.ClusterTrustBundle{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{bundleLabel: "true"}},
		Spec:       certificatesv1.ClusterTrustBundleSpec{SignerName: signer, TrustBundle: trust},
	}
}

// During a rotation the signer has two bundles, and the pool has the CA
// of each.
func TestTrustAnchorReadsEveryBundleOfTheSigner(t *testing.T) {
	first, second := caPEM(t), caPEM(t)
	clientset := fake.NewSimpleClientset(
		bundle("media.liken.sh:api:1", signerName, first),
		bundle("media.liken.sh:api:2", signerName, second))

	pool, err := trustAnchor(context.Background(), clientset)
	if err != nil {
		t.Fatalf("reading the trust anchor: %v", err)
	}
	want := x509.NewCertPool()
	want.AppendCertsFromPEM([]byte(first + second))
	if !pool.Equal(want) {
		t.Fatal("the pool does not have the CA of each bundle")
	}
}

func TestTrustAnchorRefusesASignerWithNoCA(t *testing.T) {
	cases := map[string][]runtime.Object{
		"no bundle":                    nil,
		"only another signer's":        {bundle("display.liken.sh:api:1", "display.liken.sh/api", caPEM(t))},
		"a bundle with no certificate": {bundle("media.liken.sh:api:1", signerName, "not a certificate")},
	}
	for name, objects := range cases {
		t.Run(name, func(t *testing.T) {
			clientset := fake.NewSimpleClientset(objects...)
			if _, err := trustAnchor(context.Background(), clientset); err == nil {
				t.Fatal("trustAnchor returned no error")
			}
		})
	}
}

func apiPod(name string, ready bool) *corev1.Pod {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: operatorNamespace,
			Labels:    map[string]string{"app": apiServiceName},
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}},
		},
	}
}

func TestPickReadyPod(t *testing.T) {
	clientset := fake.NewSimpleClientset(apiPod("down", false), apiPod("up", true))
	got, err := pickReadyPod(context.Background(), clientset)
	if err != nil {
		t.Fatalf("picking a Ready pod: %v", err)
	}
	if got != "up" {
		t.Fatalf("pickReadyPod = %q, want up", got)
	}
}

func TestPickReadyPodWithNoneReady(t *testing.T) {
	clientset := fake.NewSimpleClientset(apiPod("down", false))
	if _, err := pickReadyPod(context.Background(), clientset); err == nil {
		t.Fatal("pickReadyPod returned no error with no Ready pod")
	}
}

func TestBearerToken(t *testing.T) {
	if got, err := bearerToken(&rest.Config{BearerToken: "inline"}); err != nil || got != "inline" {
		t.Fatalf("bearerToken(inline) = (%q, %v)", got, err)
	}

	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("from-file\n"), 0o600); err != nil {
		t.Fatalf("writing the token file: %v", err)
	}
	if got, err := bearerToken(&rest.Config{BearerTokenFile: file}); err != nil || got != "from-file" {
		t.Fatalf("bearerToken(file) = (%q, %v)", got, err)
	}

	if got, err := bearerToken(&rest.Config{}); err != nil || got != "" {
		t.Fatalf("bearerToken(none) = (%q, %v), want an empty token and no error", got, err)
	}
}

// clientKeyPairPEM returns a self-signed certificate and its private
// key, both PEM, for a config that authenticates with a client
// certificate.
func clientKeyPairPEM(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "caller"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating a certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshaling the key: %v", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

func TestClientCertificate(t *testing.T) {
	certPEM, keyPEM := clientKeyPairPEM(t)
	config := &rest.Config{TLSClientConfig: rest.TLSClientConfig{CertData: certPEM, KeyData: keyPEM}}
	accessor, err := clientCertificate(config)
	if err != nil {
		t.Fatalf("reading the client certificate: %v", err)
	}
	if accessor == nil {
		t.Fatal("clientCertificate found no certificate in a client-certificate context")
	}
	certificate, err := accessor(&tls.CertificateRequestInfo{})
	if err != nil || len(certificate.Certificate) == 0 {
		t.Fatalf("the accessor returned (%v, %v), want a certificate", certificate, err)
	}
}

func TestClientCertificateAbsent(t *testing.T) {
	accessor, err := clientCertificate(&rest.Config{})
	if err != nil {
		t.Fatalf("reading the client certificate: %v", err)
	}
	if accessor != nil {
		t.Fatal("clientCertificate found a certificate in a context that carries none")
	}
}
