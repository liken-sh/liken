package main

// The watches of the operator, and the loop that runs a pass for each
// wake. A watch on every Broker and every Bridge, on each kind of object
// that the operator creates for a Broker, and on each CA ConfigMap that
// an external Broker names wakes the pass. A watch on the signer's
// requests, on its ClusterTrustBundles, and on the CA's Secret wakes
// the authority. The handlers only wake, and the pass reads what it
// needs from the stores.

import (
	"context"
	"fmt"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
)

var (
	requestsResource = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "podcertificaterequests"}
	bundlesResource  = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "clustertrustbundles"}
	secretsResource  = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// signerSelector selects the requests and the bundles of this signer.
const signerSelector = "spec.signerName=" + signerName

// retryDelay is the wait before the pass that follows a failed pass,
// for example one whose write failed while the API server restarted.
const retryDelay = 30 * time.Second

// run starts the watches, the authority, and a pass for each wake, until
// ctx ends. It returns after the running pass finishes, every
// connection to an external Broker has closed, and every watch has
// stopped, so the caller can release the Lease on return.
func (o *operator) run(ctx context.Context, watcher dynamic.Interface, a *authority) {
	o.ctx = ctx
	wake := make(chan struct{}, 1)
	passWake := func() { poke(wake) }
	authorityWake := func() { poke(a.wake) }
	o.connector.changed = passWake
	o.states = newStateConnector(o.connector.dial, a.clientIdentity)
	o.states.changed = passWake
	o.configMaps = newConfigMapWatches(watcher, passWake)
	// A collection is not synced after a refused watch, so the loops
	// skip each wake until the API server accepts a watch again.
	// Recovered then wakes them the same way as the first read.
	options := func(handler cache.ResourceEventHandler, synced func()) informer.Options {
		return informer.Options{Handler: handler, Synced: synced, Recovered: synced, UnreadyOnWatchError: true}
	}

	brokers := informer.Start(ctx, watcher, informer.Source{Resource: brokersResource},
		options(specHandler(func() { passWake(); authorityWake() }), func() { passWake(); authorityWake() }))
	view := brokers.View()
	view.Whole = true
	o.brokers = informer.Held{View: view, Versions: memo.New()}
	bridges := informer.Start(ctx, watcher, informer.Source{Resource: bridgesResource}, options(specHandler(passWake), passWake))
	bridgesView := bridges.View()
	bridgesView.Whole = true
	o.bridges = informer.Held{View: bridgesView, Versions: memo.New()}
	collections := []*informer.Collection{brokers, bridges}

	// The stores of the objects that the operator applies keep
	// managedFields, so ensure finds an object whose fields an Update
	// entry still owns without a read.
	appliedOptions := func(handler cache.ResourceEventHandler, synced func()) informer.Options {
		applied := options(handler, synced)
		applied.KeepManagedFields = true
		return applied
	}
	o.owned = map[string]informer.View{}
	for _, kind := range ownedKinds {
		owned := informer.Start(ctx, watcher, informer.Source{Resource: kind.resource, LabelSelector: kind.labelSelector()},
			appliedOptions(anyChange(passWake), passWake))
		o.owned[kind.resource.Resource] = owned.View()
		collections = append(collections, owned)
	}
	bundles := informer.Start(ctx, watcher, informer.Source{Resource: bundlesResource, FieldSelector: signerSelector},
		options(anyChange(func() { passWake(); authorityWake() }), func() { passWake(); authorityWake() }))
	o.bundles = bundles.View()
	caBundles := informer.Start(ctx, watcher, informer.Source{Resource: bundlesResource, LabelSelector: managedByLabel + "=" + managedByValue},
		appliedOptions(anyChange(passWake), passWake))
	o.caBundles = caBundles.View()
	collections = append(collections, caBundles)
	// Only the authority acts on a change to the requests or to the
	// CA's Secret. The first read of each also wakes the pass, because
	// the pass waits until every watch in collections has read its
	// collection, and no other event wakes the pass when one of these
	// is the last to read.
	requests := informer.Start(ctx, watcher, informer.Source{Resource: requestsResource, FieldSelector: signerSelector},
		options(anyChange(authorityWake), func() { passWake(); authorityWake() }))
	secret := informer.WatchOne(ctx, watcher, informer.One{Resource: secretsResource, Namespace: a.namespace, Name: caSecretName, What: "the CA's Secret"},
		func(*corev1.Secret) { authorityWake() }, func() { passWake(); authorityWake() })
	collections = append(collections, bundles, requests, secret)

	a.requests = func() []certificatesv1.PodCertificateRequest {
		return informer.CachedList[certificatesv1.PodCertificateRequest](requests.View())
	}
	a.bundles = func() []certificatesv1.ClusterTrustBundle {
		return informer.CachedList[certificatesv1.ClusterTrustBundle](bundles.View())
	}
	// A pod gets a broker's server names only when the Broker is managed
	// and its ServiceAccount is the one that the operator created for it.
	// A ServiceAccount of the same name that a person created means that
	// the Broker is NameInUse, and its pods are not the broker's.
	a.brokers = func(namespace, name string) (*broker, bool) {
		b, found := informer.Cached[broker](o.brokers.View, namespace+"/"+name)
		if !found {
			return nil, false
		}
		account := o.stored(serviceAccounts, namespace, name)
		if account == nil || !account.ownedBy(b) {
			return nil, false
		}
		return b, true
	}
	a.ready = func() bool { return brokers.Synced() && bundles.Synced() && requests.Synced() && secret.Synced() }
	authorityDone := make(chan struct{})
	go func() {
		defer close(authorityDone)
		a.run(ctx)
	}()

	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
		case <-wake:
		case <-retry:
		}
		// select chooses randomly among ready cases, so a wake that
		// arrives together with ctx.Done may be chosen. Check ctx here so
		// that no pass starts after the stop.
		if ctx.Err() != nil {
			o.connector.stop()
			o.states.stop()
			o.configMaps.stop()
			<-authorityDone
			for _, collection := range collections {
				<-collection.Done()
			}
			return
		}
		retry = nil
		if !o.ready(collections) {
			continue
		}
		if err := o.pass(); err != nil {
			fmt.Fprintf(o.log, "mqtt-operator: %v\n", err)
			retry = time.After(retryDelay)
		}
	}
}

// ready reports whether every watch has read its collection once. A
// pass before that would take an object that is not in the store yet
// for one that does not exist.
func (o *operator) ready(collections []*informer.Collection) bool {
	for _, collection := range collections {
		if !collection.Synced() {
			return false
		}
	}
	return true
}

// poke does not block. The channel buffers one signal, so a burst of
// events leads to one pass.
func poke(wake chan<- struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// anyChange wakes on every add, update, and delete.
func anyChange(signal func()) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		UpdateFunc: func(any, any) { signal() },
		DeleteFunc: func(any) { signal() },
	}
}

// specHandler wakes when a Broker or a Bridge is added or deleted, and
// when an update changes its generation, its UID, or its
// deletionTimestamp. A write to the status subresource changes none of
// them, so the operator's own status writes wake nothing. The UID is in
// the comparison because an object deleted and created again under the
// same name during a gap in the watch arrives as an update.
func specHandler(signal func()) cache.ResourceEventHandler {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { signal() },
		DeleteFunc: func(any) { signal() },
		UpdateFunc: func(previous, current any) {
			before, err := informer.Convert[objectMeta](previous)
			if err != nil {
				informer.Report("an earlier copy", err)
				signal()
				return
			}
			after, err := informer.Convert[objectMeta](current)
			if err != nil {
				informer.Report("a new copy", err)
				signal()
				return
			}
			if before.Generation != after.Generation || before.UID != after.UID ||
				(before.DeletionTimestamp == nil) != (after.DeletionTimestamp == nil) {
				signal()
			}
		},
	}
}

// objectMeta is the metadata of an object, which is all that
// specHandler reads.
type objectMeta struct {
	metav1.ObjectMeta `json:"metadata"`
}
