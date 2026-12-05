package main

// The signer of client certificates, mqtt.liken.sh/client. The kubelet
// of a pod with a podCertificate projection of the signer makes the
// pod's key and sends a PodCertificateRequest. kubernetes/podcertificates
// checks the request against the pod that the API server serves, signs
// it, and runs the CA, its rotation, and its ClusterTrustBundles. This
// file gives that package the names of this signer and the decision
// that only this operator makes: whether the pod's ServiceAccount may
// use the signer, and which DNS names its certificate has.
//
// A pod gets a certificate only when its ServiceAccount may use the
// signer: the operator asks the API server with a SubjectAccessReview,
// so a RoleBinding or a ClusterRoleBinding to the ClusterRole mqtt-client
// decides it. The certificate names the pod's namespace and
// ServiceAccount, and nothing else, so a broker's access rules can name
// a client by its ServiceAccount.

import (
	"context"
	"errors"
	"fmt"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// signerName is the signer that each projection names and the operator
// signs for.
const signerName = mqtt.SignerName

// identityDomain is the host of the URI SAN of each certificate,
// spiffe://mqtt.liken.sh/ns/<namespace>/sa/<serviceAccount>.
const identityDomain = "mqtt.liken.sh"

// The CA's Secret in the operator's namespace, and the annotations on
// it. The annotations that record the CA's state start with
// caAnnotationPrefix, such as mqtt.liken.sh/ca-step. A person sets
// compromiseAnnotation when the CA's key is compromised.
const (
	caSecretName         = "mqtt-client-ca"
	caAnnotationPrefix   = "mqtt.liken.sh/ca-"
	compromiseAnnotation = "mqtt.liken.sh/compromised"
)

// The label that each ClusterTrustBundle of the signer carries, which
// each trust projection selects on. A projection that names a signer
// selects nothing without a selector.
const (
	bundleLabel      = "mqtt.liken.sh/client-ca"
	bundleLabelValue = "true"
)

// certificateReasonPrefix starts the reason of each Event that the
// signer posts on a pod, MQTTCertificateDenied and MQTTCertificateFailed.
// The CA's Events on its Secret have no prefix.
const certificateReasonPrefix = "MQTT"

// denyNotPermitted is the reason of a denial for a ServiceAccount that
// may not use the signer.
const denyNotPermitted = "NotPermitted"

// reasonCACompromiseRestartPods is the warning Event on the CA's Secret
// after a compromise. The operator may not delete a client's pod, so a
// person deletes each one that has a certificate of the compromised CA.
const reasonCACompromiseRestartPods = "CACompromiseRestartPods"

// newSigner configures kubernetes/podcertificates for this signer.
// sources are the operator's own watches, which call the signer's Wake.
func (o *operator) newSigner(sources podcertificates.Sources) *podcertificates.Signer {
	return podcertificates.New(podcertificates.Config{
		Client:                  o.client,
		Recorder:                o.recorder,
		Log:                     o.log,
		Component:               component,
		SignerName:              signerName,
		Namespace:               o.namespace,
		SecretName:              caSecretName,
		CASubject:               "mqtt.liken.sh client CA",
		BundleLabel:             bundleLabel,
		BundleLabelValue:        bundleLabelValue,
		AnnotationPrefix:        caAnnotationPrefix,
		CompromiseAnnotation:    compromiseAnnotation,
		CertificateReasonPrefix: certificateReasonPrefix,
		Settings:                o.settings.certificates,
		Sources:                 sources,
		Decide:                  o.decide,
		Compromised:             o.compromised,
	})
}

// decide answers a request whose pod passed the checks of every signer.
func (o *operator) decide(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) podcertificates.Decision {
	namespace, account := request.Namespace, request.Spec.ServiceAccountName
	permitted, err := podcertificates.MayUse(ctx, o.client, signerName, namespace, account)
	if err != nil {
		return podcertificates.Retry(fmt.Errorf("asking whether the ServiceAccount may use the signer: %w", err))
	}
	if !permitted {
		return podcertificates.Deny(denyNotPermitted, fmt.Sprintf(
			"The ServiceAccount %s/%s may not use the signer %s. Bind it to the ClusterRole %s",
			namespace, account, signerName, clientRoleName))
	}
	names, err := o.serverNames(ctx, pod)
	if err != nil {
		return podcertificates.Retry(err)
	}
	return podcertificates.Issue(podcertificates.ServiceAccountLeaf(identityDomain, namespace, account, names...))
}

// claimedBroker is the name of the Broker whose pod the pod says it
// is: the pod carries the Broker's label and runs as the
// ServiceAccount of the Broker's name. It is empty for any other pod. A
// pod can set any label, so the signer gives the pod the broker's names
// only after it checks that the ServiceAccount is the one that the
// operator created for the Broker (serverNames). Any principal that can
// create a pod with that ServiceAccount in the namespace could also
// read the namespace's Secrets, so the namespace is the boundary of
// this trust, as it is for every ServiceAccount.
func claimedBroker(pod *corev1.Pod) string {
	name := pod.Labels[brokerLabel]
	// The API server runs a pod that names no ServiceAccount as default.
	account := pod.Spec.ServiceAccountName
	if account == "" {
		account = "default"
	}
	if name == "" || account != name {
		return ""
	}
	return name
}

// brokerServerNames are the DNS names of the Service of a managed
// Broker, so clients can check the broker's certificate against the
// address they dial.
func brokerServerNames(namespace, name string) []string {
	service := name + "." + namespace
	return []string{name, service, service + ".svc", service + ".svc.cluster.local"}
}

// serverNames answers the DNS names of the pod's certificate: the
// names of a managed Broker's Service for the Broker's own pod, and
// none for any other pod. A pod is the broker's when it claims the
// Broker (claimedBroker) and its ServiceAccount is the one that the
// operator created for the Broker. A ServiceAccount of the same name
// that a person created means that the Broker is NameInUse, and its
// pods are not the broker's.
//
// The signer reads the ServiceAccount from the API server, as it reads
// the pod. The watch of ServiceAccounts selects only the ones that the
// operator created, it can be behind the operator's own create, and
// after a refused watch it can lack one that exists. The kubelet keeps
// a certificate until its beginRefreshAt, two thirds of its life, so a
// broker's pod that got a certificate with no names from a stale store
// would fail every client's check of its name for that time.
func (o *operator) serverNames(ctx context.Context, pod *corev1.Pod) ([]string, error) {
	name := claimedBroker(pod)
	if name == "" {
		return nil, nil
	}
	b, found := informer.Cached[broker](o.brokers.View, pod.Namespace+"/"+name)
	if !found || !b.managed() {
		return nil, nil
	}
	account, err := apiclient.Get[ownedObject](o.client.WithContext(ctx), serviceAccounts.collectionPath(pod.Namespace)+"/"+name)
	if errors.Is(err, apiclient.ErrNotFound) {
		// The operator creates the ServiceAccount again from the event
		// of its deletion, so a later try finds it.
		return nil, fmt.Errorf("the pod runs as the ServiceAccount %s of the Broker %s, and the ServiceAccount does not exist", name, name)
	}
	if err != nil {
		return nil, fmt.Errorf("reading the ServiceAccount %s of the Broker %s: %w", name, name, err)
	}
	if !account.ownedBy(b) {
		return nil, nil
	}
	return brokerServerNames(pod.Namespace, name), nil
}

// compromised runs after a compromise, once the bundles contain only
// the new CA. A client's pod keeps the certificate of the compromised
// CA until the kubelet refreshes it, and every broker refuses that
// certificate. The operator's ClusterRole reads pods and does not
// delete them, because a client can be any pod in the cluster, so the
// operator asks a person to delete them. Each managed Broker's pod is
// replaced without a person, because its template names the bundles,
// and they changed.
func (o *operator) compromised(_ context.Context, secret events.ObjectReference, started time.Time) (string, error) {
	o.recorder.Warning(secret, reasonCACompromiseRestartPods, fmt.Sprintf(
		"Each pod that projects the signer %s and was created before %s has a certificate of the compromised CA, "+
			"and each broker refuses it. Delete each such pod, so that its controller creates it again with a certificate of the new CA",
		signerName, started.UTC().Format(time.RFC3339)))
	return "", nil
}
