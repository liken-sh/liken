package main

// media-api serves and calls with a leaf from its own signer,
// media.liken.sh/api. Its pod cannot project that signer, because the
// kubelet would wait for a signature that only the running media-api
// can make. So each replica reads the CA from the Secret media-api-ca
// and signs its own leaf in memory. Any replica can read the Secret,
// so a replica that does not hold the signer's Lease signs its leaf
// too. On a new cluster, a replica waits until the leader has minted
// the CA.
//
// The one leaf has the server and the client usages. media-api serves
// it to its callers, and presents it to display-api and audio-api,
// which trust the media signer's bundle.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// identityRetryWait is how long the identity waits before it reads the
// CA's Secret again after a read failed. A read that finds no CA waits
// for the watch of the Secret instead.
const identityRetryWait = 30 * time.Second

// apiServiceNames are the names that a client checks media-api's
// serving leaf against: the forms of the Service name, and localhost
// for a client of a port-forward.
func apiServiceNames(namespace string) []string {
	return []string{
		apiServiceAccount,
		apiServiceAccount + "." + namespace,
		apiServiceAccount + "." + namespace + ".svc",
		apiServiceAccount + "." + namespace + ".svc.cluster.local",
		"localhost",
	}
}

// apiIdentity is media-api's leaf and the media CAs that a caller's
// leaf can chain to.
type apiIdentity struct {
	client    *apiclient.Client
	namespace string
	lifetime  time.Duration
	metrics   *apiMetrics
	report    func(line string)

	mutex     sync.Mutex
	leaf      *tls.Certificate
	signer    *x509.Certificate
	trusted   []*x509.Certificate
	refreshAt time.Time
	waiting   bool

	signed     chan struct{}
	signedOnce sync.Once
}

func newAPIIdentity(client *apiclient.Client, namespace string, lifetime time.Duration, metrics *apiMetrics,
	report func(string)) *apiIdentity {
	return &apiIdentity{client: client, namespace: namespace, lifetime: lifetime, metrics: metrics, report: report,
		signed: make(chan struct{})}
}

// certificate answers the current leaf. The listener and the sibling
// clients call it at each handshake.
func (i *apiIdentity) certificate() (*tls.Certificate, error) {
	i.mutex.Lock()
	defer i.mutex.Unlock()
	if i.leaf == nil {
		return nil, errors.New("media-api has not signed its leaf yet, because the signer media.liken.sh/api has no CA")
	}
	return i.leaf, nil
}

// mediaCAs answers every CA of the media signer that a leaf can chain
// to: the CA that signs, the next CA during a rotation, and the retired
// CAs whose leaves have not expired.
func (i *apiIdentity) mediaCAs() []*x509.Certificate {
	if i == nil {
		return nil
	}
	i.mutex.Lock()
	defer i.mutex.Unlock()
	return i.trusted
}

// isMediaCA reports whether the certificate is one of the media CAs.
func (i *apiIdentity) isMediaCA(cert *x509.Certificate) bool {
	for _, ca := range i.mediaCAs() {
		if ca.Equal(cert) {
			return true
		}
	}
	return false
}

// refresh reads the CA and signs a new leaf when there is none, when
// the CA that signs has changed, or when the leaf has reached its
// refresh time. It answers when to refresh again: the leaf's refresh
// time, the retry wait after a failed read, or zero to wait for the
// watch of the Secret.
func (i *apiIdentity) refresh(ctx context.Context, now time.Time) time.Time {
	authority, err := podcertificates.ReadAuthority(ctx, i.client, i.namespace, mediaCASecretName, i.lifetime)
	if errors.Is(err, podcertificates.ErrNoCA) {
		i.mutex.Lock()
		first := !i.waiting && i.leaf == nil
		i.waiting = true
		i.mutex.Unlock()
		if first {
			i.report(fmt.Sprintf("waiting for the leader of the Lease %s/%s to mint the CA in the Secret %s/%s",
				i.namespace, mediaSignerLease, i.namespace, mediaCASecretName))
		}
		return time.Time{}
	}
	if err != nil {
		i.report(fmt.Sprintf("reading the CA from the Secret %s/%s: %v", i.namespace, mediaCASecretName, err))
		return now.Add(identityRetryWait)
	}
	i.mutex.Lock()
	defer i.mutex.Unlock()
	i.trusted = authority.Trusted
	if i.leaf != nil && authority.Issuing.Certificate.Equal(i.signer) && now.Before(i.refreshAt) {
		return i.refreshAt
	}
	leaf, err := authority.Identity(podcertificates.ServiceAccountLeaf(mediaSignerDomain, i.namespace, apiServiceAccount,
		apiServiceNames(i.namespace)...), i.lifetime, now)
	if err != nil {
		i.report(fmt.Sprintf("signing the leaf of media-api: %v", err))
		return now.Add(identityRetryWait)
	}
	i.leaf, i.signer = &leaf, authority.Issuing.Certificate
	lifetime := leaf.Leaf.NotAfter.Sub(leaf.Leaf.NotBefore)
	i.refreshAt = leaf.Leaf.NotBefore.Add(lifetime * 2 / 3)
	i.metrics.observeExpiry(leaf.Leaf.NotAfter)
	i.signedOnce.Do(func() { close(i.signed) })
	return i.refreshAt
}

// follow watches the CA's Secret and refreshes the leaf on each change,
// so a new CA signs the next leaf at once. Between changes, a timer
// fires at the leaf's refresh time, which is a deadline and not a
// check for a change. It returns when ctx ends.
func (i *apiIdentity) follow(ctx context.Context, watcher dynamic.Interface) {
	wake := make(chan struct{}, 1)
	notify := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	secret := informer.One{Resource: secretResource, Namespace: i.namespace, Name: mediaCASecretName,
		What: "the Secret " + i.namespace + "/" + mediaCASecretName}
	watch := informer.WatchOne(ctx, watcher, secret, func(*corev1.Secret) { notify() }, nil)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		var due <-chan time.Time
		if next := i.refresh(ctx, time.Now()); !next.IsZero() {
			timer.Reset(max(time.Until(next), 0))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			<-watch.Done()
			return
		case <-wake:
		case <-due:
		}
		timer.Stop()
	}
}
