package main

// audio-api's own leaf. The API's pod cannot project the signer that it
// runs, because the kubelet would wait for a signature that only the
// running API can make. So each replica reads the CA from the Secret
// audio-api-ca and signs a leaf for itself in memory. The leaf names the
// ServiceAccount audio-api and the names of the Service, and it has both
// usages. The API serves it on its public port and presents it to each
// capture pod that it dials.
//
// Any replica can read the Secret, so a replica does not wait for the
// Lease to sign its leaf. On a new cluster, a replica has no leaf until
// the leader has minted the CA, and its /readyz answers 503 until then.
//
// The leaf has the lifetime of the signer's setting. The identity signs
// a new one at the first handshake after two thirds of that lifetime,
// and at once when the CA that signs changes, so no timer renews it.

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

type apiIdentity struct {
	// leaf is the template of the API's leaf.
	leaf     podcertificates.Leaf
	lifetime time.Duration
	now      func() time.Time
	// signed, when it is not nil, runs after each new leaf, with its
	// end, for audio_api_certificate_expiry_seconds.
	signed func(notAfter time.Time)

	mu        sync.Mutex
	authority *podcertificates.Authority
	current   *tls.Certificate
	refreshAt time.Time
}

func newAPIIdentity(namespace string, lifetime time.Duration) *apiIdentity {
	names := append(serviceNames(apiService, namespace), "localhost")
	return &apiIdentity{
		leaf:     podcertificates.ServiceAccountLeaf(signerDomain, namespace, apiServiceAccount, names...),
		lifetime: lifetime,
		now:      time.Now,
	}
}

// serviceNames returns the names that a client in the cluster can use
// to reach the Service, which the API's leaf lists as DNS names.
// localhost, which the API's leaf also lists, is for a client of a
// port-forward, as the guides show it.
func serviceNames(service, namespace string) []string {
	return []string{
		service,
		service + "." + namespace,
		service + "." + namespace + ".svc",
		service + "." + namespace + ".svc.cluster.local",
	}
}

// adopt takes the CA that the Secret contains now. A change of the CA
// that signs drops the leaf, so the next handshake presents a leaf of
// the new CA. During a rotation the new CA is published first and signs
// later, so a peer trusts it before the API's leaf changes.
func (i *apiIdentity) adopt(authority *podcertificates.Authority) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil || !bytes.Equal(i.authority.Issuing.Certificate.Raw, authority.Issuing.Certificate.Raw) {
		i.current = nil
	}
	i.authority = authority
}

// certificate answers the API's leaf, and signs a new one when there is
// none or when the old one is past two thirds of its life.
func (i *apiIdentity) certificate() (*tls.Certificate, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil {
		return nil, podcertificates.ErrNoCA
	}
	now := i.now()
	if i.current != nil && now.Before(i.refreshAt) {
		return i.current, nil
	}
	pair, err := i.authority.Identity(i.leaf, i.lifetime, now)
	if err != nil {
		return nil, err
	}
	i.current = &pair
	life := pair.Leaf.NotAfter.Sub(pair.Leaf.NotBefore)
	i.refreshAt = pair.Leaf.NotBefore.Add(life * 2 / 3)
	if i.signed != nil {
		i.signed(pair.Leaf.NotAfter)
	}
	return i.current, nil
}

// trusted answers every CA of the signer that a peer's leaf can come
// from: the CA that signs, a new CA that is published, and each retired
// CA whose leaves have not expired.
func (i *apiIdentity) trusted() []*x509.Certificate {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil {
		return nil
	}
	return i.authority.Trusted
}

// pool answers the CAs of trusted as a pool, for the check of a capture
// pod's leaf.
func (i *apiIdentity) pool() (*x509.CertPool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil {
		return nil, podcertificates.ErrNoCA
	}
	return i.authority.Pool(), nil
}

func (i *apiIdentity) ready() bool {
	_, err := i.certificate()
	return err == nil
}
