package podcertificates

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// Leaf is what the operator puts in a leaf: its subject, its URI SAN,
// its DNS names, and its extended key usages. The signer adds the key,
// the serial, and the times.
type Leaf struct {
	// CommonName is the subject's common name. It can be empty, as in
	// library-operator's leaves.
	CommonName string
	// URI is the URI SAN, such as
	// spiffe://mqtt.liken.sh/ns/media/sa/player.
	URI string
	// DNSNames are the names that a client checks a server against.
	DNSNames []string
	// ExtKeyUsages are the leaf's extended key usages.
	ExtKeyUsages []x509.ExtKeyUsage
}

// ServiceAccountUser is the user that the API server gives a
// ServiceAccount's token, system:serviceaccount:<namespace>:<name>. A
// leaf's common name has this form, so that a server names a peer the
// way a TokenReview does.
func ServiceAccountUser(namespace, serviceAccount string) string {
	return "system:serviceaccount:" + namespace + ":" + serviceAccount
}

// ServiceAccountGroups are the groups that the API server gives a
// ServiceAccount's token.
func ServiceAccountGroups(namespace string) []string {
	return []string{"system:serviceaccounts", "system:serviceaccounts:" + namespace, "system:authenticated"}
}

// ServiceAccountURI is the URI SAN of a ServiceAccount's leaf in the
// domain, such as spiffe://display.liken.sh/ns/liken-system/sa/display-api.
func ServiceAccountURI(domain, namespace, serviceAccount string) string {
	return "spiffe://" + domain + "/ns/" + namespace + "/sa/" + serviceAccount
}

// ServiceAccountLeaf is a leaf that names a ServiceAccount and nothing
// else about its pod, with the client usage, and with the server usage
// when it has DNS names.
func ServiceAccountLeaf(domain, namespace, serviceAccount string, dnsNames ...string) Leaf {
	usages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if len(dnsNames) > 0 {
		usages = append(usages, x509.ExtKeyUsageServerAuth)
	}
	return Leaf{
		CommonName:   ServiceAccountUser(namespace, serviceAccount),
		URI:          ServiceAccountURI(domain, namespace, serviceAccount),
		DNSNames:     dnsNames,
		ExtKeyUsages: usages,
	}
}

// Issued is a signed leaf and the times that a request's status records.
type Issued struct {
	Certificate *x509.Certificate
	// PEM is the leaf alone, which the status carries. Each peer has the
	// CA from its bundle, and an ML-DSA-87 CA would add about 7.6 KB to
	// each handshake.
	PEM            string
	NotBefore      time.Time
	BeginRefreshAt time.Time
	NotAfter       time.Time
}

// Authority is the CA that signs now and every CA that a peer trusts.
type Authority struct {
	Issuing *CA
	Trusted []*x509.Certificate
	// LeafLifetime, when it is not zero, caps each leaf. An old CA leaves
	// the bundles LeafLifetime after it stops signing, so a longer leaf
	// would outlive the trust in its CA.
	LeafLifetime time.Duration
}

// Pool is the CAs that a peer trusts.
func (a *Authority) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	for _, cert := range a.Trusted {
		pool.AddCert(cert)
	}
	return pool
}

// Sign signs publicKey for the leaf, for at most lifetime. notBefore is
// a minute in the past, for a peer whose clock is behind. The leaf ends
// no later than its CA, because a peer refuses a chain whose CA has
// expired, and beginRefreshAt is two thirds of the way through it.
func (a *Authority) Sign(publicKey any, leaf Leaf, lifetime time.Duration, now time.Time) (Issued, error) {
	var uris []*url.URL
	if leaf.URI != "" {
		uri, err := url.Parse(leaf.URI)
		if err != nil {
			return Issued{}, fmt.Errorf("reading the URI SAN %q: %w", leaf.URI, err)
		}
		uris = []*url.URL{uri}
	}
	if a.LeafLifetime > 0 {
		lifetime = min(lifetime, a.LeafLifetime)
	}
	ca := a.Issuing
	notBefore := now.Add(-clockSkew).Truncate(time.Second)
	notAfter := notBefore.Add(lifetime)
	if notAfter.After(ca.Certificate.NotAfter) {
		notAfter = ca.Certificate.NotAfter
		lifetime = notAfter.Sub(notBefore)
	}
	template := &x509.Certificate{
		SerialNumber: randomSerial(),
		Subject:      pkix.Name{CommonName: leaf.CommonName},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		URIs:         uris,
		DNSNames:     leaf.DNSNames,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  leaf.ExtKeyUsages,
	}
	cert, err := certify(template, ca.Certificate, publicKey, ca.Key)
	if err != nil {
		return Issued{}, fmt.Errorf("signing the leaf: %w", err)
	}
	return Issued{
		Certificate:    cert,
		PEM:            string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})),
		NotBefore:      notBefore,
		BeginRefreshAt: notBefore.Add(lifetime * 2 / 3),
		NotAfter:       notAfter,
	}, nil
}

// Identity signs a new P-384 key for the leaf, for a pod of the
// operator itself. A podCertificate projection of the operator's own
// signer would wait for a signature that only the running operator can
// make, so the operator signs its own leaf in memory.
func (a *Authority) Identity(leaf Leaf, lifetime time.Duration, now time.Time) (tls.Certificate, error) {
	// GenerateKey fails only when its random source fails, and
	// crypto/rand.Reader does not return an error.
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	issued, err := a.Sign(key.Public(), leaf, lifetime, now)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{issued.Certificate.Raw}, PrivateKey: key, Leaf: issued.Certificate}, nil
}

// ErrNoCA is the error of a read of the authority before the leader has
// minted the CA.
var ErrNoCA = errors.New("the signer has no CA yet")
