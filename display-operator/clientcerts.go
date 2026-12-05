package main

// A caller can authenticate with a client certificate in place of a
// Bearer token. The API accepts a certificate from one of these CAs:
//
//   - The cluster's client CA, which the API server publishes in a
//     ConfigMap. The user is the certificate's subject common name and
//     the groups are its organizations, as in kube-apiserver. So a
//     person can read a screen with the credentials in their
//     kubeconfig, under the RBAC rules bound to them.
//   - The CA of display.liken.sh/api, or of media.liken.sh/api, which
//     signs the client leaf of a pod. The user is the ServiceAccount in
//     the leaf's URI SAN, with the groups that a TokenReview gives that
//     ServiceAccount's token. So media-api reaches this API with the
//     leaf that it signs for itself, and sends no token.
//
// The listener verifies a certificate against every CA at once, and the
// API then reads which CA the verified chain ends at, so a certificate
// from one CA is never read as another kind.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The API server writes the client CA's PEM bundle to this ConfigMap
// key when it starts and again whenever the CA changes.
const (
	clientCANamespace = "kube-system"
	clientCAConfigMap = "extension-apiserver-authentication"
	clientCAKey       = "client-ca-file"
)

// clientAnchors are the CAs of the cluster's client CA bundle. An
// update replaces the list and never changes it in place, because a
// handshake can be reading the old list.
type clientAnchors struct {
	mu           sync.RWMutex
	certificates []*x509.Certificate
}

func (a *clientAnchors) set(certificates []*x509.Certificate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.certificates = certificates
}

// current returns the CAs, and none before the first load, so an early
// handshake verifies no certificate of the cluster's client CA.
func (a *clientAnchors) current() []*x509.Certificate {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.certificates
}

// load reads the ConfigMap and replaces the anchors with its CAs.
// During a CA rotation the key has more than one certificate, and the
// API trusts all of them.
func (a *clientAnchors) load(c *apiclient.Client) error {
	configMap, err := apiclient.Get[ConfigMap](c, configMapsPath(clientCANamespace)+"/"+clientCAConfigMap)
	if err != nil {
		return fmt.Errorf("reading the ConfigMap %s: %w", clientCAConfigMap, err)
	}
	return a.setFromConfigMap(configMap)
}

// setFromConfigMap replaces the anchors with the CAs in the ConfigMap.
// It returns an error and leaves the anchors unchanged when the
// ConfigMap has no certificate.
func (a *clientAnchors) setFromConfigMap(configMap *ConfigMap) error {
	anchorPEM := configMap.Data[clientCAKey]
	if anchorPEM == "" {
		return fmt.Errorf("the ConfigMap %s has no %s", clientCAConfigMap, clientCAKey)
	}
	certificates := parseCertificates([]byte(anchorPEM))
	if len(certificates) == 0 {
		return fmt.Errorf("the %s of the ConfigMap %s holds no certificate", clientCAKey, clientCAConfigMap)
	}
	a.set(certificates)
	return nil
}

// keepClientAnchors watches the ConfigMap and updates anchors on every
// change, so a rotated CA takes effect without a restart. When the
// ConfigMap is deleted or has no certificate, it logs the problem and
// keeps the current anchors, because they still verify the certificates
// the cluster has issued.
func keepClientAnchors(ctx context.Context, watcher dynamic.Interface, anchors *clientAnchors) {
	authority := informer.One{Resource: configMapResource, Namespace: clientCANamespace, Name: clientCAConfigMap,
		What: "the ConfigMap " + clientCAConfigMap}
	<-informer.WatchOne(ctx, watcher, authority, func(configMap *ConfigMap) {
		if configMap == nil {
			fmt.Fprintf(os.Stderr, "the ConfigMap %s was deleted, so the API server keeps the client authority it has\n", clientCAConfigMap)
			return
		}
		if err := anchors.setFromConfigMap(configMap); err != nil {
			fmt.Fprintf(os.Stderr, "keeping the client authority the API server has: %v\n", err)
		}
	}, nil).Done()
}

// signerTrust is the CAs of one signer of pod leaves, and the domain
// that the URI SAN of each of its leaves names.
type signerTrust struct {
	domain       string
	certificates func() []*x509.Certificate
}

// callerAuthorities are the CAs that a caller's certificate can chain
// to: the cluster's client CA, and the signers of pod leaves.
type callerAuthorities struct {
	cluster *clientAnchors
	signers []signerTrust
}

// pool is every CA, which the listener verifies a client's certificate
// against. It never fails, because a caller with a Bearer token needs no
// CA, and an empty pool verifies no certificate. A nil pool would make
// Go fall back to the system root store, which has none of this
// cluster's CAs.
func (a callerAuthorities) pool() (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if a.cluster != nil {
		for _, cert := range a.cluster.current() {
			pool.AddCert(cert)
		}
	}
	for _, signer := range a.signers {
		for _, cert := range signer.certificates() {
			pool.AddCert(cert)
		}
	}
	return pool, nil
}

// certificateCaller returns the caller that a verified client
// certificate identifies, and false when there is none. It reads only a
// certificate that the listener verified, and it verifies the chain
// again against the CAs that the API trusts now. A connection stays open
// after its handshake, and a CA can retire or be dropped after a
// compromise in that time, so a leaf of such a CA, or a leaf that has
// expired, identifies no one.
//
// A chain that ends at a signer's CA names the ServiceAccount in its URI
// SAN. A chain that ends at the cluster's client CA names the user in
// its common name and the groups in its organizations, with no uid or
// extra. A leaf that names no user identifies no one either. In each
// such case authenticate tries the Bearer token next.
func (a callerAuthorities) certificateCaller(state *tls.ConnectionState) (*caller, bool) {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return nil, false
	}
	leaf, intermediates := state.PeerCertificates[0], state.PeerCertificates[1:]
	for _, signer := range a.signers {
		if !chainsTo(leaf, intermediates, signer.certificates()) {
			continue
		}
		namespace, serviceAccount, named := serviceAccountOf(leaf, signer.domain)
		if !named {
			return nil, false
		}
		return &caller{
			Username: podcertificates.ServiceAccountUser(namespace, serviceAccount),
			Groups:   podcertificates.ServiceAccountGroups(namespace),
		}, true
	}
	if a.cluster == nil || !chainsTo(leaf, intermediates, a.cluster.current()) || leaf.Subject.CommonName == "" {
		return nil, false
	}
	return &caller{Username: leaf.Subject.CommonName, Groups: leaf.Subject.Organization}, true
}

// chainsTo reports whether the client leaf verifies now against the CAs.
func chainsTo(leaf *x509.Certificate, intermediates []*x509.Certificate, authorities []*x509.Certificate) bool {
	if len(authorities) == 0 {
		return false
	}
	roots, between := x509.NewCertPool(), x509.NewCertPool()
	for _, cert := range authorities {
		roots.AddCert(cert)
	}
	for _, cert := range intermediates {
		between.AddCert(cert)
	}
	_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: between,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err == nil
}

// serviceAccountOf reads the namespace and the ServiceAccount from the
// leaf's URI SAN, spiffe://<domain>/ns/<namespace>/sa/<serviceAccount>.
// A leaf of another domain, or with any other form, names no one.
func serviceAccountOf(leaf *x509.Certificate, domain string) (string, string, bool) {
	if len(leaf.URIs) != 1 {
		return "", "", false
	}
	uri := leaf.URIs[0]
	if uri.Scheme != "spiffe" || uri.Host != domain {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(uri.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "ns" || parts[2] != "sa" || parts[1] == "" || parts[3] == "" {
		return "", "", false
	}
	return parts[1], parts[3], true
}

func containsCertificate(certificates []*x509.Certificate, cert *x509.Certificate) bool {
	for _, held := range certificates {
		if bytes.Equal(held.Raw, cert.Raw) {
			return true
		}
	}
	return false
}

// parseCertificates reads each CERTIFICATE block of a PEM bundle, and
// skips a block that does not parse.
func parseCertificates(bundle []byte) []*x509.Certificate {
	var certificates []*x509.Certificate
	for {
		var block *pem.Block
		block, bundle = pem.Decode(bundle)
		if block == nil {
			return certificates
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
			certificates = append(certificates, cert)
		}
	}
}

// trustFile answers the CAs in a file of a clusterTrustBundle
// projection, read again at each call, because the kubelet replaces the
// file when the signer's CAs change. A file that does not exist answers
// none, because the kubelet writes no file for an optional projection
// whose signer has no bundle, such as media.liken.sh/api on a cluster
// with no media-operator.
func trustFile(path string) func() []*x509.Certificate {
	return func() []*x509.Certificate {
		bundle, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(os.Stderr, "%s: reading the trust bundle %s: %v\n", apiComponent, path, err)
			}
			return nil
		}
		return parseCertificates(bundle)
	}
}

// withALPN returns a server configuration whose configuration for each
// client also offers HTTP/2. The configuration that GetConfigForClient
// returns replaces the server's own, so without this every connection
// would fall back to HTTP/1.1.
func withALPN(config *tls.Config) *tls.Config {
	perClient := config.GetConfigForClient
	config.NextProtos = []string{"h2", "http/1.1"}
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		chosen, err := perClient(hello)
		if err != nil {
			return nil, err
		}
		chosen.NextProtos = config.NextProtos
		return chosen, nil
	}
	return config
}
