//go:build !pod

package main

// The gossip authority's watches, in the operator process. The
// authority starts with the operator's other watches, in the leader, and
// reads the member pods from the operator's own watches of them.

import (
	"context"
	"fmt"
	"os"

	certificatesv1 "k8s.io/api/certificates/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
)

var (
	requestResource = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "podcertificaterequests"}
	bundleResource  = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "clustertrustbundles"}
	secretResource  = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// startGossipAuthority starts the authority's watches and its goroutine,
// which run until ctx ends. The watch of the requests selects this
// signer's name: Kubernetes 1.37 serves spec.signerName as a field of a
// PodCertificateRequest (pkg/apis/certificates/v1/conversion.go and the
// registry's getAttrs), so the store holds no other signer's requests. A
// cluster that does
// not serve the kind fails each list, and the reflector lists it again
// after its backoff, so the authority reports it as not served until a
// list succeeds.
func (o *operator) startGossipAuthority(ctx context.Context, client dynamic.Interface, watched *watches) *gossipAuthority {
	authority := newGossipAuthority(o.client, o.recorder, o.metrics, o.gossip, o.namespace, o.wake)
	authority.log = os.Stdout
	wake := func() { poke(authority.wake) }
	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { wake() },
		UpdateFunc: func(any, any) { wake() },
		DeleteFunc: func(any) { wake() },
	}
	report := func(what string) func(error) {
		return func(err error) { fmt.Fprintf(os.Stderr, "listing the %s: %v\n", what, err) }
	}
	requests := informer.Start(ctx, client, informer.Source{Resource: requestResource,
		FieldSelector: "spec.signerName=" + gossipSignerName}, informer.Options{
		Handler: handler, Synced: authority.markServed, ListFailed: func(err error) {
			report("pod certificate requests")(err)
			// The API server answers a kind that it does not serve with
			// NotFound, and refuses the list with Forbidden when the
			// operator's role does not grant it. Each is an answer, and
			// each Catalog reports CertificatesUnavailable.
			if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
				authority.markUnserved()
			}
		},
	})
	bundles := informer.Start(ctx, client, informer.Source{Resource: bundleResource,
		LabelSelector: gossipBundleLabelKey + "=" + gossipBundleLabelValue}, informer.Options{
		Handler: handler, Synced: wake, ListFailed: report("gossip CA bundles"),
	})
	secret := informer.Start(ctx, client, informer.Source{Resource: secretResource, Namespace: o.namespace,
		FieldSelector: "metadata.name=" + gossipCASecret}, informer.Options{
		Handler: handler, Synced: wake, ListFailed: report("gossip CA Secret"),
	})
	authority.requests = func() []certificatesv1.PodCertificateRequest {
		return informer.CachedList[certificatesv1.PodCertificateRequest](requests.View())
	}
	authority.bundles = func() []certificatesv1.ClusterTrustBundle {
		return informer.CachedList[certificatesv1.ClusterTrustBundle](bundles.View())
	}
	authority.cachedPod = func(namespace, name string) (*Pod, bool) {
		key := informer.Key(&ObjectMeta{Namespace: namespace, Name: name})
		if pod, found := informer.Cached[Pod](watched.memberPods.view(), key); found {
			return pod, true
		}
		return informer.Cached[Pod](watched.progressMembers.view(), key)
	}
	authority.ready = func() bool {
		return watched.memberPods.read.Load() && watched.progressMembers.read.Load() &&
			bundles.Synced() && secret.Synced()
	}
	// The signer handles no request until both pod watches have read
	// their collections, and their first read wakes the pass and not the
	// authority, so the authority waits on that event here.
	go func() {
		for _, done := range []chan struct{}{watched.memberPods.readDone, watched.progressMembers.readDone} {
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
		}
		wake()
	}()
	go authority.run(ctx)
	return authority
}
