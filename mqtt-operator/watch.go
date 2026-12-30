package main

// The watches of the operator, and the loop that runs a pass for each
// wake. A watch on every Broker and every Bridge, on each kind of object
// that the operator creates for a Broker, and on each CA ConfigMap that
// an external Broker names wakes the pass. A watch on the signer's
// requests, on its ClusterTrustBundles, and on the CA's Secret wakes
// the signer. The handlers only wake, and the pass reads what it
// needs from the stores.

import (
	"context"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/failurelog"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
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

// run starts the watches, the signer, and a pass for each wake, until
// ctx ends. It returns after the running pass finishes, every
// connection to an external Broker has closed, the signer has stopped,
// and every watch has stopped, so the caller can release the Lease on
// return.
func (o *operator) run(ctx context.Context, watcher dynamic.Interface) {
	o.ctx = ctx
	wake := make(chan struct{}, 1)
	passWake := func() { poke(wake) }
	// The signer reads the operator's own watches of its requests, its
	// bundles, and the CA's Secret, which the pass reads too. The
	// collections exist before the signer runs, and only its rounds call
	// these sources.
	var brokers, bundles, requests, secret *informer.Collection
	signer := o.newSigner(podcertificates.Sources{
		Requests: func() []certificatesv1.PodCertificateRequest {
			return informer.CachedList[certificatesv1.PodCertificateRequest](requests.View())
		},
		Bundles: func() []certificatesv1.ClusterTrustBundle {
			return informer.CachedList[certificatesv1.ClusterTrustBundle](bundles.View())
		},
		// The decision reads the Brokers for a broker's DNS names.
		Synced:         func() bool { return brokers.Synced() && bundles.Synced() && secret.Synced() },
		RequestsSynced: func() bool { return requests.Synced() },
	})
	both := func() { passWake(); signer.Wake() }
	o.connector.changed = passWake
	o.states = newStateConnector(o.connector.dial, clientIdentity(signer, o.namespace, o.settings.certificates.LeafLifetime))
	o.states.changed = passWake
	o.configMaps = newConfigMapWatches(watcher, passWake)
	// A collection is not synced after a refused watch, so the loops
	// skip each wake until the API server accepts a watch again.
	// Recovered then wakes them the same way as the first read.
	options := func(handler cache.ResourceEventHandler, synced func()) informer.Options {
		return informer.Options{Handler: handler, Synced: synced, Recovered: synced, UnreadyOnWatchError: true}
	}

	brokers = informer.Start(ctx, watcher, informer.Source{Resource: brokersResource}, options(specHandler(both), both))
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
	for _, kind := range watchedKinds {
		owned := informer.Start(ctx, watcher, informer.Source{Resource: kind.resource, LabelSelector: kind.labelSelector()},
			appliedOptions(anyChange(passWake), passWake))
		o.owned[kind.resource.Resource] = owned.View()
		collections = append(collections, owned)
	}
	bundles = informer.Start(ctx, watcher, informer.Source{Resource: bundlesResource, FieldSelector: signerSelector},
		options(anyChange(both), both))
	o.bundles = bundles.View()
	caBundles := informer.Start(ctx, watcher, informer.Source{Resource: bundlesResource, LabelSelector: managedByLabel + "=" + managedByValue},
		appliedOptions(anyChange(passWake), passWake))
	o.caBundles = caBundles.View()
	collections = append(collections, caBundles)
	// Only the signer acts on a change to the requests. The first read
	// also wakes the pass, because the pass waits until every watch in
	// collections has read its collection, and no other event wakes the
	// pass when this one is the last to read. A change to the CA's
	// Secret wakes both, because the pass keeps each broker's pod while
	// no CA signs (pass.go).
	requests = informer.Start(ctx, watcher, informer.Source{Resource: requestsResource, FieldSelector: signerSelector},
		options(anyChange(signer.Wake), both))
	secret = informer.WatchOne(ctx, watcher, informer.One{Resource: secretsResource, Namespace: o.namespace, Name: caSecretName, What: "the CA's Secret"},
		func(*corev1.Secret) { both() }, both)
	collections = append(collections, bundles, requests, secret)
	o.caSecret = func() (*corev1.Secret, bool) {
		return informer.Cached[corev1.Secret](secret.View(), o.namespace+"/"+caSecretName)
	}
	signerDone := make(chan struct{})
	go func() {
		defer close(signerDone)
		signer.Run(ctx)
	}()

	passes := failurelog.Lines("mqtt-operator", failurelog.To(o.log))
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
			<-signerDone
			for _, collection := range collections {
				<-collection.Done()
			}
			return
		}
		retry = nil
		if !o.ready(collections) {
			continue
		}
		err := o.pass()
		passes.Result(err)
		if err != nil {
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
