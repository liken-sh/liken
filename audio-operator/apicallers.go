package main

// The API asks each caller for a client certificate, and accepts one
// from any of these CAs:
//
//   - The cluster's client CA (apiclientca.go). The user is the common
//     name, and the groups are the organizations. This is a person's
//     kubeconfig certificate.
//   - The CAs of this API's own signer, audio.liken.sh/api, which the
//     API reads from the Secret audio-api-ca.
//   - The CAs of media-operator's signer, media.liken.sh/api, which the
//     kubelet writes into the API's pod from an optional
//     clusterTrustBundle projection. media-api presents a leaf of its
//     own signer when it calls this API. On a cluster without
//     media-operator the file does not exist, and the API trusts no
//     media CA.
//
// A leaf of a signer names a ServiceAccount in its URI SAN,
// spiffe://<domain>/ns/<namespace>/sa/<name>. The API gives that caller
// the user and groups that a TokenReview gives the ServiceAccount's
// token, so the SubjectAccessReview applies the RBAC bindings of the
// ServiceAccount.
//
// The API checks which CA verifies the leaf, and reads the leaf only
// in the form of that CA. So a kubeconfig certificate with a URI SAN
// names its common name, and a signer's leaf whose common name looks
// like a person names its ServiceAccount. A leaf of one signer that
// names the domain of the other signer names nobody.
//
// The certificate is optional, with VerifyClientCertIfGiven, so a
// caller can send a bearer token instead. A certificate that fails
// verification ends the handshake before any route runs.

import (
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"os"
	"strings"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// The signer of media-operator, whose client leaves the API accepts.
const (
	mediaSignerName = "media.liken.sh/api"
	mediaDomain     = "media.liken.sh"
)

const mediaCAVariable = "MEDIA_CA_FILE"

// mediaCAFile is the path of media-operator's CAs in deploy/api.yaml.
const mediaCAFile = "/var/run/secrets/media.liken.sh/api/ca.pem"

// callerTrust is every CA whose client certificates the API accepts.
// Each function answers the CAs at the time of the call.
type callerTrust struct {
	cluster func() []*x509.Certificate
	own     func() []*x509.Certificate
	media   func() []*x509.Certificate
}

// trustFile answers the certificates of a file at each call, and none
// when the file does not exist or cannot be read. The kubelet replaces
// the file when a CA of the signer changes.
func trustFile(path string) func() []*x509.Certificate {
	return func() []*x509.Certificate {
		text, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		return parseCertificates(text)
	}
}

// pool answers the CAs that the handshake verifies a client's chain
// against. An empty pool accepts no certificate, and a caller can still
// send a token.
func (t callerTrust) pool() (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	for _, source := range []func() []*x509.Certificate{t.cluster, t.own, t.media} {
		for _, cert := range read(source) {
			pool.AddCert(cert)
		}
	}
	return pool, nil
}

// caller reads the identity of the client certificate that the
// handshake verified. A connection can outlive its leaf and the CA that
// signed it: an HTTP/2 connection carries requests for as long as the
// caller keeps it busy, the API server rotates its client CA, and the
// signers retire a CA or drop every old CA after a compromise. So each
// request verifies the leaf again, with its expiry, against the CAs
// that the API trusts now.
//
// The signers come first and the cluster's client CA last, as in
// display-api and media-api. The CA that verifies the leaf chooses how
// the API reads it. A leaf that verifies against no current CA names
// nobody. caller answers false for a connection with no verified
// chain, and the request then falls back to the bearer token, and gets
// a 401 when it has none.
func (t callerTrust) caller(state *tls.ConnectionState) (caller, bool) {
	if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return caller{}, false
	}
	leaf := state.PeerCertificates[0]
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	verifies := func(source func() []*x509.Certificate) bool {
		roots := read(source)
		if len(roots) == 0 {
			return false
		}
		pool := x509.NewCertPool()
		for _, root := range roots {
			pool.AddCert(root)
		}
		_, err := leaf.Verify(x509.VerifyOptions{Roots: pool, Intermediates: intermediates,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
		return err == nil
	}
	switch {
	case verifies(t.own):
		return serviceAccountCaller(leaf, signerDomain)
	case verifies(t.media):
		return serviceAccountCaller(leaf, mediaDomain)
	case verifies(t.cluster) && leaf.Subject.CommonName != "":
		return caller{Username: leaf.Subject.CommonName, Groups: leaf.Subject.Organization}, true
	}
	return caller{}, false
}

// read answers the CAs of a source, and none for a source that is not
// set.
func read(source func() []*x509.Certificate) []*x509.Certificate {
	if source == nil {
		return nil
	}
	return source()
}

// serviceAccountCaller reads the ServiceAccount from the leaf's one URI
// SAN, which must be spiffe://<domain>/ns/<namespace>/sa/<name>.
func serviceAccountCaller(leaf *x509.Certificate, domain string) (caller, bool) {
	if len(leaf.URIs) != 1 {
		return caller{}, false
	}
	namespace, account, found := serviceAccountOf(leaf.URIs[0], domain)
	if !found {
		return caller{}, false
	}
	return caller{
		Username: podcertificates.ServiceAccountUser(namespace, account),
		Groups:   podcertificates.ServiceAccountGroups(namespace),
	}, true
}

// serviceAccountOf answers the namespace and the name of a URI SAN of
// the domain.
func serviceAccountOf(uri *url.URL, domain string) (string, string, bool) {
	if uri.Scheme != "spiffe" || uri.Host != domain || uri.RawQuery != "" || uri.Fragment != "" {
		return "", "", false
	}
	parts := strings.Split(uri.Path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "ns" || parts[3] != "sa" || parts[2] == "" || parts[4] == "" {
		return "", "", false
	}
	return parts[2], parts[4], true
}

// apiTLSConfig is the configuration of the public listener. It reads
// the API's leaf and the CAs at each handshake, so a new leaf or a
// rotated CA applies to the next connection without a restart.
//
// net/http adds NextProtos only to the server's own configuration, and
// the configuration of each handshake replaces it, so without
// NextProtos every caller would negotiate HTTP/1.1.
func apiTLSConfig(settings podtls.Settings, identity *apiIdentity, trust callerTrust) *tls.Config {
	config := settings.ServerConfig(identity.certificate, trust.pool, tls.VerifyClientCertIfGiven)
	perHandshake := config.GetConfigForClient
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		handshake, err := perHandshake(hello)
		if err != nil {
			return nil, err
		}
		handshake.NextProtos = []string{"h2", "http/1.1"}
		return handshake, nil
	}
	config.NextProtos = []string{"h2", "http/1.1"}
	return config
}
