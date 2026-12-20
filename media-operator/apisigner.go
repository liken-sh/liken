package main

// media-api runs the signer media.liken.sh/api, which issues a client
// leaf to each pod that may call media-api with one. The CA is in the
// Secret media-api-ca, and its certificates are in the
// ClusterTrustBundles media.liken.sh:api:<serial>. display-api and
// audio-api project those bundles, so they accept media-api's own leaf.
// Only the replica that holds the Lease media-api-signer runs the
// signer, because two signers would race on the Secret and on each
// request's one status write.

import (
	"context"
	"fmt"
	"io"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The names of the media signer, which the display and audio operators
// also use: they project the bundles by the signer name and the label.
const (
	mediaSignerName           = "media.liken.sh/api"
	mediaSignerDomain         = "media.liken.sh"
	mediaCASecretName         = "media-api-ca"
	mediaBundleLabel          = "media.liken.sh/api-ca"
	mediaCAAnnotationPrefix   = "media.liken.sh/ca-"
	mediaCompromiseAnnotation = "media.liken.sh/compromised"
	mediaSignerLease          = "media-api-signer"
	mediaClientRole           = "media-api-client"
)

// apiServiceAccount is media-api's own ServiceAccount, and the name of
// its Service.
const apiServiceAccount = "media-api"

// The reasons of the signer's own refusal and Event.
const (
	denyNotPermitted              = "NotPermitted"
	denySignedInMemory            = "SignedInMemory"
	reasonCACompromiseRestartPods = "CACompromiseRestartPods"
)

// mediaSigner decides the leaf of each request for media.liken.sh/api.
type mediaSigner struct {
	client    *apiclient.Client
	recorder  *events.Recorder
	namespace string
}

// decide issues a client leaf to a pod whose ServiceAccount may use
// the signer. A binding to the ClusterRole media-api-client grants
// that. media-api signs its own serving leaf in memory from the issuing
// CA. No pod of its own ServiceAccount needs a leaf from the signer, so
// decide refuses that request.
func (m *mediaSigner) decide(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) podcertificates.Decision {
	serviceAccount := request.Spec.ServiceAccountName
	if pod.Namespace == m.namespace && serviceAccount == apiServiceAccount {
		return podcertificates.Deny(denySignedInMemory, fmt.Sprintf(
			"media-api signs its own leaf in memory, so the ServiceAccount %s/%s gets no leaf of the signer %s; remove its podCertificate projection",
			m.namespace, apiServiceAccount, mediaSignerName))
	}
	allowed, err := podcertificates.MayUse(ctx, m.client, mediaSignerName, pod.Namespace, serviceAccount)
	if err != nil {
		return podcertificates.Retry(fmt.Errorf("asking whether the ServiceAccount %s/%s may use the signer: %w",
			pod.Namespace, serviceAccount, err))
	}
	if !allowed {
		return podcertificates.Deny(denyNotPermitted, fmt.Sprintf(
			"The ServiceAccount %s/%s may not use the signer %s. Bind it to the ClusterRole %s",
			pod.Namespace, serviceAccount, mediaSignerName, mediaClientRole))
	}
	return podcertificates.Issue(podcertificates.ServiceAccountLeaf(mediaSignerDomain, pod.Namespace, serviceAccount))
}

// compromised runs after the signer has replaced the CA. media-api's own
// leaf follows the Secret, so it is signed again from the new CA. The
// client pods can be in any namespace, and media-api does not delete
// them, so it posts a warning that tells the owner to restart them.
func (m *mediaSigner) compromised(_ context.Context, secret events.ObjectReference, started time.Time) (string, error) {
	m.recorder.Warning(secret, reasonCACompromiseRestartPods, fmt.Sprintf(
		"Delete each pod that projects the signer %s and started before %s, because its leaf is from the replaced CA",
		mediaSignerName, started.UTC().Format(time.RFC3339)))
	return "media-api signed its own leaf from the new CA", nil
}

// signerConfig is the configuration of the signer. client must be the
// client whose write guard is the Lease.
func (m *mediaSigner) config(settings podcertificates.Settings, log io.Writer, reports podcertificates.Reports) podcertificates.Config {
	return podcertificates.Config{
		Client:               m.client,
		Recorder:             m.recorder,
		Log:                  log,
		Component:            apiComponent,
		SignerName:           mediaSignerName,
		Namespace:            m.namespace,
		SecretName:           mediaCASecretName,
		CASubject:            mediaSignerName + " CA",
		BundleLabel:          mediaBundleLabel,
		BundleLabelValue:     "true",
		AnnotationPrefix:     mediaCAAnnotationPrefix,
		CompromiseAnnotation: mediaCompromiseAnnotation,
		Settings:             settings,
		Decide:               m.decide,
		Compromised:          m.compromised,
		Reports:              reports,
	}
}

// runSigner runs the signer in each term that this replica holds the
// Lease media-api-signer, until ctx ends. Each CA that the signer reads
// also goes into the ConfigMap media-api-ca, for the clients of an
// older release.
func runSigner(ctx context.Context, client *apiclient.Client, watcher dynamic.Interface, lease *rest.Config, namespace, pod string,
	settings podcertificates.Settings, log io.Writer) {
	report := func(line string) { fmt.Fprintln(log, apiComponent+": "+line) }
	campaignSigner(ctx, lease, namespace, pod, report, func(term context.Context, mayWrite func() error) bool {
		guarded := client.WithWaitContext(term).WithWriteGuard(mayWrite)
		recorder := events.New(context.Background(), guarded, apiComponent, events.Options{Log: log})
		m := &mediaSigner{client: guarded, recorder: recorder, namespace: namespace}
		legacy := &legacyCAPublisher{client: guarded, namespace: namespace, report: func(line string) { fmt.Fprintln(log, line) }}
		var signer *podcertificates.Signer
		signer = podcertificates.New(m.config(settings, log, podcertificates.Reports{
			CA: func(*podcertificates.CA, string) {
				if authority, err := signer.Authority(); err == nil {
					legacy.publish(authority.Trusted)
				}
			},
		}))
		follows := make(chan struct{})
		go func() {
			defer close(follows)
			legacy.follow(term, watcher)
		}()
		watches := signer.Watch(term, watcher, nil)
		signer.Run(term)
		<-watches
		<-follows
		shutdown, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
		defer cancel()
		if err := recorder.Shutdown(shutdown); err != nil {
			report(fmt.Sprintf("the Event recorder of the signer did not shut down: %v", err))
			return false
		}
		return true
	})
}
