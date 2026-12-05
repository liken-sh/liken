package podcertificates

import (
	"context"

	certificatesv1 "k8s.io/api/certificates/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
)

var (
	requestsResource = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "podcertificaterequests"}
	bundlesResource  = schema.GroupVersionResource{Group: "certificates.k8s.io", Version: "v1", Resource: "clustertrustbundles"}
	secretsResource  = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// Watch starts the watches of the signer's requests, its bundles, and
// the CA's Secret, sets the signer's Sources to them, and wakes the
// signer on each change. Call it before Run. ready, when it is not nil,
// reports whether the operator's own watches that CachedPod reads have
// read their collections, and the operator calls Wake when they have.
// The returned channel closes after every watch has stopped, which is
// after ctx ends.
//
// Kubernetes 1.37 serves spec.signerName as a field of a
// PodCertificateRequest and of a ClusterTrustBundle, so the stores have
// no other signer's objects. A cluster that does not serve the requests
// fails each list, and the reflector lists again after its backoff, so
// the signer runs the CA and answers no request until a list succeeds.
func (s *Signer) Watch(ctx context.Context, client dynamic.Interface, ready func() bool) <-chan struct{} {
	c := s.config
	wake := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { s.Wake() },
		UpdateFunc: func(any, any) { s.Wake() },
		DeleteFunc: func(any) { s.Wake() },
	}
	signer := "spec.signerName=" + c.SignerName
	listed := func() {
		if c.Reports.RequestsListed != nil {
			c.Reports.RequestsListed()
		}
		s.Wake()
	}
	requests := informer.Start(ctx, client, informer.Source{Resource: requestsResource, FieldSelector: signer},
		informer.Options{Handler: wake, Synced: listed, ListFailed: func(err error) {
			// The API server answers a kind that it does not serve with
			// NotFound, and refuses the list with Forbidden when the
			// operator's role does not grant it. Each is an answer about
			// the cluster, and any other failure is not.
			if (apierrors.IsNotFound(err) || apierrors.IsForbidden(err)) && c.Reports.RequestsUnserved != nil {
				c.Reports.RequestsUnserved()
			}
		}})
	bundles := informer.Start(ctx, client, informer.Source{Resource: bundlesResource, FieldSelector: signer},
		informer.Options{Handler: wake, Synced: s.Wake})
	secret := informer.Start(ctx, client, informer.Source{Resource: secretsResource, Namespace: c.Namespace,
		FieldSelector: "metadata.name=" + c.SecretName}, informer.Options{Handler: wake, Synced: s.Wake})
	s.config.Sources = Sources{
		Requests: func() []certificatesv1.PodCertificateRequest {
			return informer.CachedList[certificatesv1.PodCertificateRequest](requests.View())
		},
		Bundles: func() []certificatesv1.ClusterTrustBundle {
			return informer.CachedList[certificatesv1.ClusterTrustBundle](bundles.View())
		},
		Synced: func() bool {
			return bundles.Synced() && secret.Synced() && (ready == nil || ready())
		},
		RequestsSynced: requests.Synced,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, collection := range []*informer.Collection{requests, bundles, secret} {
			<-collection.Done()
		}
	}()
	return done
}
