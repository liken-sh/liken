package main

// The trust that a client of a Broker needs, in status.trustBundle. A
// client pod mounts the CA of the broker's certificate through a
// clusterTrustBundle projection, which the kubelet writes and keeps
// current. A managed Broker's certificate comes from the signer, so the
// projection selects the signer's bundles. An external Broker names its
// CA in a ConfigMap, and a pod can mount a ConfigMap only from its own
// namespace. So the operator publishes that CA in a ClusterTrustBundle
// with no signer, named mqtt.liken.sh.<namespace>.<name>, and the
// projection names it.
//
// A cluster-scoped object cannot have a namespaced owner, so the garbage
// collector does not delete a bundle with its Broker. The operator
// deletes each bundle of its own that no external Broker names.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// managedTrustBundle selects the bundles of the signer, which contain
// the CA of every managed Broker's certificate.
func managedTrustBundle() *trustBundle {
	return &trustBundle{SignerName: signerName,
		LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{bundleLabel: bundleLabelValue}}}
}

// externalBundleName names the ClusterTrustBundle of an external
// Broker's CA. A bundle with no signer has a name with no colon.
func externalBundleName(b *broker) string {
	return "mqtt.liken.sh." + b.Namespace + "." + b.Name
}

// maxBundleNameLength is the longest name the API server accepts, the
// length of a DNS subdomain.
const maxBundleNameLength = 253

// publishExternalCAs writes the bundle of each external Broker that
// names a CA, and deletes each of the operator's bundles that no Broker
// names. It answers the Brokers, by namespace/name, whose bundle
// exists with its CA.
func (o *operator) publishExternalCAs(brokers map[string]*broker) (map[string]bool, error) {
	published := map[string]bool{}
	wanted := map[string]bool{}
	var failures []error
	for key, b := range brokers {
		if b.managed() || b.Spec.External.CertificateAuthority == nil {
			continue
		}
		name := externalBundleName(b)
		if len(name) > maxBundleNameLength {
			fmt.Fprintf(o.log, "mqtt-operator: the Broker %s has no ClusterTrustBundle, because the name %s is longer than %d characters\n",
				key, name, maxBundleNameLength)
			continue
		}
		wanted[name] = true
		stored, found := informer.Cached[ownedObject](o.caBundles, name)
		ca, known, err := o.externalCA(b)
		switch {
		case !known || err != nil:
			// The operator keeps the bundle that it published while the
			// ConfigMap is unread or unreadable, so the clients keep the
			// last CA that the owner gave. The Broker's Reachable
			// condition reports a ConfigMap that it cannot read.
			published[key] = found
		default:
			written, err := o.writeBundle(b, name, string(ca), stored)
			if err != nil {
				failures = append(failures, fmt.Errorf("publishing the CA of the Broker %s: %w", key, err))
			}
			published[key] = written
		}
	}
	for _, stored := range informer.CachedList[ownedObject](o.caBundles) {
		if wanted[stored.Name] {
			continue
		}
		err := o.client.RequestJSON(http.MethodDelete, bundlesPath+"/"+url.PathEscape(stored.Name), nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			failures = append(failures, fmt.Errorf("deleting the ClusterTrustBundle %s: %w", stored.Name, err))
		}
	}
	return published, errors.Join(failures...)
}

// writeBundle creates the bundle when the watch does not have it, and
// applies it when its applied annotation differs from the digest of
// what the operator would write now. It answers whether the bundle has
// the CA. A bundle of the same name that the operator did not create is
// left as it is.
func (o *operator) writeBundle(b *broker, name, ca string, stored *ownedObject) (bool, error) {
	bundle := certificatesv1.ClusterTrustBundle{
		TypeMeta: metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
			managedByLabel: managedByValue, brokerLabel: b.Name,
		}},
		Spec: certificatesv1.ClusterTrustBundleSpec{TrustBundle: ca},
	}
	digest := hashOf(bundle)
	if stored != nil && stored.Annotations[appliedAnnotation] == digest {
		return true, nil
	}
	bundle.Annotations = map[string]string{appliedAnnotation: digest}
	body, err := json.Marshal(bundle)
	if err != nil {
		return false, err
	}
	if stored == nil {
		err := o.client.RequestJSON(http.MethodPost, bundlesPath, body, nil)
		if errors.Is(err, apiclient.ErrConflict) {
			// The watch selects only the operator's bundles, so a
			// conflict is a bundle that someone else created, or one
			// that the operator created and the watch has not delivered
			// yet. The watch's event wakes the next pass, which applies
			// the operator's own.
			fmt.Fprintf(o.log, "mqtt-operator: the ClusterTrustBundle %s exists, and the operator writes it only when it has the label %s=%s\n",
				name, managedByLabel, managedByValue)
			return false, nil
		}
		return err == nil, err
	}
	path := bundlesPath + "/" + url.PathEscape(name) + "?fieldManager=" + fieldManager + "&force=true"
	if err := o.client.Request(http.MethodPatch, path, "application/apply-patch+yaml", body, nil); err != nil {
		return false, err
	}
	return true, nil
}
