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
// A client of an external Broker whose bundle is not published would
// find no bundle in status.trustBundle, and check the broker against the
// CAs of its own image, which do not have the CA that the Broker names.
// So such a Broker publishes no address until its bundle is published,
// and a client waits, as it waits for any Broker with no address. Its
// CertificateAuthorityPublished condition says why.
//
// A cluster-scoped object cannot have a namespaced owner, so the garbage
// collector does not delete a bundle with its Broker. The operator
// deletes each bundle of its own that no external Broker names: one with
// its label and a name that it could have written.

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// bundlesPath is the API path of the ClusterTrustBundles.
const bundlesPath = "/apis/certificates.k8s.io/v1/clustertrustbundles"

// managedTrustBundle selects the bundles of the signer, which contain
// the CA of every managed Broker's certificate.
func managedTrustBundle() *trustBundle {
	return &trustBundle{SignerName: signerName,
		LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{bundleLabel: bundleLabelValue}}}
}

// externalBundlePrefix starts the name of each ClusterTrustBundle that
// the operator writes for an external Broker. A bundle with no signer
// has a name with no colon.
const externalBundlePrefix = "mqtt.liken.sh."

// externalBundleName names the ClusterTrustBundle of an external
// Broker's CA.
func externalBundleName(b *broker) string {
	return externalBundlePrefix + b.Namespace + "." + b.Name
}

// conditionTrustPublished says whether the ClusterTrustBundle of an
// external Broker that names a CA has the CA. Only such a Broker has it.
const conditionTrustPublished = "CertificateAuthorityPublished"

// The reasons of CertificateAuthorityPublished. NameInUse,
// WriteRefused, and CertificateAuthorityUnavailable have the meaning
// they have in Available and Reachable.
const (
	reasonPublished                = "Published"
	reasonPublishing               = "Publishing"
	reasonNameTooLong              = "NameTooLong"
	reasonNotACertificateAuthority = "NotACertificateAuthority"
)

// trustOutcome is the CertificateAuthorityPublished condition that a
// pass decided for one external Broker that names a CA.
type trustOutcome struct {
	status  conditions.Status
	reason  string
	message string
}

// withoutAddress is the end of the message of each outcome that is not
// Published.
const withoutAddress = ", so the Broker publishes no address and its clients wait"

// applyTrust sets the trust of a Broker's next status from the outcome
// of its bundle: the bundle and the address when the bundle has the CA,
// and neither when it does not. A Broker that names no external CA has
// no condition.
func applyTrust(next *brokerStatus, b *broker, outcome trustOutcome) {
	if b.managed() || b.Spec.External.CertificateAuthority == nil {
		next.Conditions = slices.DeleteFunc(next.Conditions, func(c condition) bool { return c.Type == conditionTrustPublished })
		return
	}
	conditions.Set(&next.Conditions, condition{Type: conditionTrustPublished, Status: outcome.status,
		ObservedGeneration: b.Generation, Reason: outcome.reason, Message: outcome.message})
	if outcome.status == conditions.True {
		next.TrustBundle = &trustBundle{Name: externalBundleName(b)}
		return
	}
	next.Address, next.TrustBundle = "", nil
}

// maxBundleNameLength is the longest name the API server accepts, the
// length of a DNS subdomain.
const maxBundleNameLength = 253

// publishExternalCAs writes the bundle of each external Broker that
// names a CA, and deletes each of the operator's bundles that no Broker
// names. It answers the outcome of each such Broker, by namespace/name.
func (o *operator) publishExternalCAs(brokers map[string]*broker) (map[string]trustOutcome, error) {
	outcomes := map[string]trustOutcome{}
	wanted := map[string]bool{}
	var failures []error
	for key, b := range brokers {
		if b.managed() || b.Spec.External.CertificateAuthority == nil {
			continue
		}
		name := externalBundleName(b)
		configMap := b.Spec.External.CertificateAuthority.ConfigMapName
		published := trustOutcome{conditions.True, reasonPublished,
			fmt.Sprintf("The ClusterTrustBundle %s has the CA of the ConfigMap %s", name, configMap)}
		if len(name) > maxBundleNameLength {
			outcomes[key] = trustOutcome{conditions.False, reasonNameTooLong, fmt.Sprintf(
				"The name of the Broker's ClusterTrustBundle, %s, has %d characters, more than the %d that the API server accepts; rename the Broker or its namespace"+withoutAddress,
				name, len(name), maxBundleNameLength)}
			continue
		}
		wanted[name] = true
		stored, found := informer.Cached[ownedObject](o.caBundles, name)
		ca, known, err := o.externalCA(b)
		switch {
		case (!known || err != nil) && found:
			// The operator keeps the bundle that it published while the
			// ConfigMap is unread or unreadable, so the clients keep the
			// last CA that the owner gave. The Broker's Reachable
			// condition reports a ConfigMap that it cannot read.
			outcomes[key] = published
		case !known:
			outcomes[key] = trustOutcome{conditions.Unknown, reasonPublishing,
				fmt.Sprintf("The operator has not read the ConfigMap %s yet"+withoutAddress, configMap)}
		case err != nil:
			outcomes[key] = trustOutcome{conditions.False, reasonCertificateAuthorityUnavailable,
				upperFirst(err.Error()) + withoutAddress}
		default:
			anchors, refused := trustAnchors(ca, configMap)
			if refused != nil {
				outcomes[key] = *refused
				continue
			}
			err := o.writeBundle(b, name, anchors, stored)
			switch {
			case err == nil:
				outcomes[key] = published
			case errors.Is(err, errNameInUse):
				outcomes[key] = trustOutcome{conditions.False, reasonNameInUse, fmt.Sprintf(
					"The ClusterTrustBundle %s exists, and mqtt-operator did not create it; delete it, or rename the Broker"+withoutAddress, name)}
				// The watch selects only the operator's bundles, so the
				// deletion of the other bundle posts no event. The error
				// makes the loop try the pass again after retryDelay.
				failures = append(failures, fmt.Errorf("publishing the CA of the Broker %s: the ClusterTrustBundle %s: %w", key, name, err))
			default:
				outcomes[key] = trustOutcome{conditions.False, reasonWriteRefused,
					fmt.Sprintf("The API server refused the write of the ClusterTrustBundle %s: %v"+withoutAddress, name, err)}
				failures = append(failures, fmt.Errorf("publishing the CA of the Broker %s: %w", key, err))
			}
		}
	}
	for _, stored := range informer.CachedList[ownedObject](o.caBundles) {
		// Another tool can set the label managed-by=mqtt-operator on a
		// bundle of its own, so the operator deletes only a bundle whose
		// name it could have written.
		if wanted[stored.Name] || !strings.HasPrefix(stored.Name, externalBundlePrefix) {
			continue
		}
		err := o.client.RequestJSON(http.MethodDelete, bundlesPath+"/"+url.PathEscape(stored.Name), nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			failures = append(failures, fmt.Errorf("deleting the ClusterTrustBundle %s: %w", stored.Name, err))
		}
	}
	return outcomes, errors.Join(failures...)
}

// trustAnchors answers the CAs of an external Broker as the
// spec.trustBundle of its ClusterTrustBundle. The API server refuses a
// bundle with a certificate that is not a CA, or with one certificate
// twice (validateTrustBundle in k8s.io/kubernetes
// pkg/apis/certificates/validation). Go and OpenSSL accept both as
// trust anchors, so the operator's own connection to the broker and a
// Bridge's file can use a CA that a bundle cannot have.
//
// A CA listed twice, as in a chain that someone wrote into the
// ConfigMap twice, adds nothing to the CAs that a client trusts, so
// trustAnchors keeps its first copy. A certificate that is not a CA,
// such as a broker's self-signed certificate, is the anchor that a
// client needs, and a bundle without it would make each client refuse
// the broker. So trustAnchors refuses the whole CA and names the
// certificate, and the operator writes no bundle.
//
// The API server also refuses a bundle of more than 1 MiB. The data of
// the ConfigMap has the same limit, so only a ConfigMap at that limit
// can reach it, and the API server's answer then sets WriteRefused.
func trustAnchors(certs []*x509.Certificate, configMap string) (string, *trustOutcome) {
	var anchors []*x509.Certificate
	for _, cert := range certs {
		if !cert.IsCA || !cert.BasicConstraintsValid {
			return "", &trustOutcome{conditions.False, reasonNotACertificateAuthority, fmt.Sprintf(
				"The certificate with the subject %q in the ConfigMap %s is not a CA, and a ClusterTrustBundle can contain only CAs; put the CA that signed the broker's certificate in the ConfigMap"+withoutAddress,
				cert.Subject.String(), configMap)}
		}
		if !slices.ContainsFunc(anchors, cert.Equal) {
			anchors = append(anchors, cert)
		}
	}
	return string(podcertificates.EncodeCertificates(anchors...)), nil
}

// writeBundle creates the bundle when the watch does not have it, and
// applies it when its applied annotation differs from the digest of
// what the operator would write now. A bundle of the same name that the
// operator did not create is left as it is, and the error is
// errNameInUse. The bundle's fields belong to the operator's Apply entry,
// for the reason in apply.go.
func (o *operator) writeBundle(b *broker, name, ca string, stored *ownedObject) error {
	bundle := certificatesv1.ClusterTrustBundle{
		TypeMeta: metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
			managedByLabel: managedByValue, brokerLabel: b.Name,
		}},
		Spec: certificatesv1.ClusterTrustBundleSpec{TrustBundle: ca},
	}
	digest := hashOf(bundle)
	path := bundlesPath + "/" + url.PathEscape(name)
	if stored != nil {
		if moved, err := moveToApply(o.client, path, stored.ObjectMeta); !moved || err != nil {
			return err
		}
		if stored.Annotations[appliedAnnotation] == digest {
			return nil
		}
	}
	bundle.Annotations = map[string]string{appliedAnnotation: digest}
	body, err := json.Marshal(bundle)
	if err != nil {
		return err
	}
	if stored == nil {
		var created ownedObject
		err := o.client.RequestJSON(http.MethodPost, bundlesPath+"?fieldManager="+fieldManager, body, &created)
		if err == nil {
			_, err = moveToApply(o.client, path, created.ObjectMeta)
			return err
		}
		if !errors.Is(err, apiclient.ErrConflict) {
			return err
		}
		// The watch selects only the operator's bundles, so a conflict
		// is a bundle that someone else created, or one that the
		// operator created and the watch has not delivered yet. The
		// label of the stored bundle tells them apart.
		var existing ownedObject
		if err := o.client.RequestJSON(http.MethodGet, path, nil, &existing); err != nil {
			return err
		}
		if existing.Labels[managedByLabel] != managedByValue || existing.Labels[brokerLabel] != b.Name {
			return errNameInUse
		}
		// The watch's event wakes the next pass, which applies the
		// operator's own bundle.
		return nil
	}
	return o.client.Request(http.MethodPatch, path+"?fieldManager="+fieldManager+"&force=true", "application/apply-patch+yaml", body, nil)
}
