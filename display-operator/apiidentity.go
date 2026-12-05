package main

// display-api's own leaf. The API signs it in memory from the CA in the
// Secret display-api-ca, because a podCertificate projection of its own
// signer would wait for a signature that only the running API can make.
// Any replica can read the Secret, so a replica that does not hold the
// signer's Lease serves too. On a new cluster, the API serves no
// handshake and reports not ready until the leader has minted the CA.
//
// The leaf is a serving leaf with both usages. It names the forms of the
// Service's name and localhost, for a client of a port-forward, and the
// API presents the same leaf as its client leaf to the capture servers.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// apiServiceName is the name of the API's Service and of its
// ServiceAccount.
const apiServiceName = "display-api"

// serviceNames returns the DNS names of the API's Service, and
// localhost for a client that connects through a port-forward.
func serviceNames(namespace string) []string {
	return []string{
		apiServiceName,
		apiServiceName + "." + namespace,
		apiServiceName + "." + namespace + ".svc",
		apiServiceName + "." + namespace + ".svc.cluster.local",
		"localhost",
	}
}

// apiIdentity is the API's leaf and the CAs of its signer. load reads
// the CA again each time the Secret changes. certificate signs a new
// leaf at a handshake once two thirds of the leaf's life have passed,
// as the kubelet refreshes a projected leaf, so no timer runs.
type apiIdentity struct {
	namespace string
	lifetime  time.Duration
	read      func(ctx context.Context) (*podcertificates.Authority, error)
	readings  *apiMetrics
	now       func() time.Time

	mu        sync.Mutex
	authority *podcertificates.Authority
	leaf      *tls.Certificate
	refreshAt time.Time
}

// load reads the CA, and signs a new leaf when the API has none or when
// another CA signs now: after a rotation, a compromise, or a deletion of
// the Secret. ErrNoCA means that the leader has not minted the CA yet.
func (i *apiIdentity) load(ctx context.Context) error {
	authority, err := i.read(ctx)
	if err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	changed := i.authority == nil || i.authority.Issuing.Serial() != authority.Issuing.Serial()
	i.authority = authority
	if i.leaf != nil && !changed {
		return nil
	}
	return i.sign()
}

// sign signs a new leaf from the authority. The caller holds mu.
func (i *apiIdentity) sign() error {
	now := i.now()
	leaf, err := i.authority.Identity(podcertificates.ServiceAccountLeaf(signerDomain, i.namespace, apiServiceName,
		serviceNames(i.namespace)...), i.lifetime, now)
	if err != nil {
		return fmt.Errorf("signing the API's leaf: %w", err)
	}
	i.leaf = &leaf
	i.refreshAt = leaf.Leaf.NotBefore.Add(leaf.Leaf.NotAfter.Sub(leaf.Leaf.NotBefore) * 2 / 3)
	i.readings.certificateExpires(leaf.Leaf.NotAfter)
	return nil
}

// certificate answers the leaf for a handshake, as a server or as a
// client.
func (i *apiIdentity) certificate() (*tls.Certificate, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.leaf == nil {
		return nil, errors.New("the API has no leaf yet, because the signer has not minted its CA")
	}
	if !i.now().Before(i.refreshAt) {
		if err := i.sign(); err != nil {
			return nil, err
		}
	}
	return i.leaf, nil
}

// trusted answers the CAs of the signer: the one that signs now, the
// next one during a rotation, and each retired one whose leaves have not
// expired.
func (i *apiIdentity) trusted() (*x509.CertPool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil {
		return nil, podcertificates.ErrNoCA
	}
	return i.authority.Pool(), nil
}

// trustedCertificates answers the same CAs as trusted, as a list, and
// none before the API has read the CA.
func (i *apiIdentity) trustedCertificates() []*x509.Certificate {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.authority == nil {
		return nil
	}
	return i.authority.Trusted
}

// ready reports whether the API has a leaf to serve.
func (i *apiIdentity) ready() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.leaf != nil
}

// keep watches the CA's Secret and loads the CA at each change, until
// ctx ends. The leader writes the Secret at each step of a rotation and
// after a compromise, so each new CA reaches the API without a timer.
func (i *apiIdentity) keep(ctx context.Context, watcher dynamic.Interface) {
	secret := informer.One{Resource: secretResource, Namespace: i.namespace, Name: caSecretName, What: "the Secret " + caSecretName}
	<-informer.WatchOne(ctx, watcher, secret, func(*Secret) { i.loadUntilRead(ctx) }, nil).Done()
}

// loadUntilRead loads the CA, and tries again after
// podcertificates.CARetryWait while the read fails. A read that fails
// is not a change of the Secret, so no event of the watch would bring
// the CA otherwise.
func (i *apiIdentity) loadUntilRead(ctx context.Context) {
	for {
		err := i.load(ctx)
		switch {
		case err == nil:
			return
		case errors.Is(err, podcertificates.ErrNoCA):
			fmt.Printf("%s: waiting for the signer's leader to mint the CA in the Secret %s\n", apiComponent, caSecretName)
			return
		}
		fmt.Fprintf(os.Stderr, "%s: reading the CA, trying again in %s: %v\n", apiComponent, podcertificates.CARetryWait, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(podcertificates.CARetryWait):
		}
	}
}
