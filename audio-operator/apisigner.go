package main

// audio-api signs PodCertificateRequests for the signer
// audio.liken.sh/api, through kubernetes/podcertificates. The signer
// issues two kinds of leaf from one CA:
//
//   - A capture pod, which runs as the ServiceAccount audio-capture in
//     the API's namespace, gets a serving leaf. Its only DNS name is
//     <node>.audio-capture, for the node that the request names. The
//     API dials a capture pod by its IP address and checks the leaf
//     for the name of the node it meant to reach, so a capture pod on
//     one node cannot answer for another node. The signer checks that
//     the pod runs on the node that the request names, and the
//     admission policy in deploy/signer.yaml allows a request only from
//     that node's kubelet.
//   - Any other pod whose ServiceAccount may use the signer gets a
//     client leaf, with no DNS name. The ClusterRole audio-api-client
//     grants that.
//
// audio-api's own pod does not project the signer, because the kubelet
// would wait for a signature that only the running API can make. The
// API signs its own leaf in memory (apiidentity.go).
//
// The CA and the signer run only in the replica that holds the Lease
// audio-api-signer, because two signers would race on the CA's Secret
// and on each request's one status write.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The names of the signer, which deploy/ repeats. Kubernetes plan 01
// fixes them, so that media-operator can name them without reading
// this component.
const (
	apiSignerName           = "audio.liken.sh/api"
	signerDomain            = "audio.liken.sh"
	apiCASecret             = "audio-api-ca"
	apiCAAnnotationPrefix   = "audio.liken.sh/ca-"
	apiCompromiseAnnotation = "audio.liken.sh/compromised"
	apiBundleLabel          = "audio.liken.sh/api-ca"
	apiSignerLease          = "audio-api-signer"
	apiClientRole           = "audio-api-client"
)

// The ServiceAccounts of the API and of the capture pods, in the API's
// namespace.
const (
	apiServiceAccount     = "audio-api"
	captureServiceAccount = "audio-capture"
)

// The reasons of the signer's own denials and Events.
const (
	denyNotPermitted = "NotPermitted"
	// denySignedInMemory refuses a request from the API's own
	// ServiceAccount. The API's pods sign their leaves in memory and
	// never project the signer.
	denySignedInMemory            = "SignedInMemory"
	reasonCACompromiseRestartPods = "CACompromiseRestartPods"
)

// captureServerName is the DNS name of the serving leaf of the capture
// pod on node, and the name that the API checks when it dials that pod.
// A node's name is a DNS subdomain, so the name is valid in a leaf.
func captureServerName(node string) string {
	return node + "." + captureServiceAccount
}

// apiDecision answers each request whose pod passed the checks that
// every signer makes. mayUse asks the API server whether a
// ServiceAccount may use the signer.
type apiDecision struct {
	namespace string
	mayUse    func(ctx context.Context, namespace, serviceAccount string) (bool, error)
}

func (d apiDecision) decide(ctx context.Context, request *certificatesv1.PodCertificateRequest, _ *corev1.Pod) podcertificates.Decision {
	namespace, account := request.Namespace, request.Spec.ServiceAccountName
	if namespace == d.namespace && account == captureServiceAccount {
		return podcertificates.Issue(podcertificates.ServiceAccountLeaf(signerDomain, namespace, account,
			captureServerName(string(request.Spec.NodeName))))
	}
	if namespace == d.namespace && account == apiServiceAccount {
		return podcertificates.Deny(denySignedInMemory, fmt.Sprintf(
			"audio-api signs the leaf of the ServiceAccount %s/%s in memory, so no pod of it projects the signer %s",
			namespace, account, apiSignerName))
	}
	permitted, err := d.mayUse(ctx, namespace, account)
	if err != nil {
		return podcertificates.Retry(fmt.Errorf("asking whether the ServiceAccount may use the signer: %w", err))
	}
	if !permitted {
		return podcertificates.Deny(denyNotPermitted, fmt.Sprintf(
			"The ServiceAccount %s/%s may not use the signer %s. Bind it to the ClusterRole %s",
			namespace, account, apiSignerName, apiClientRole))
	}
	return podcertificates.Issue(podcertificates.ServiceAccountLeaf(signerDomain, namespace, account))
}

// apiCompromise runs after a compromise of the CA, once the bundles
// contain only the new CA. Each capture pod has a leaf of the old CA
// until the kubelet refreshes it, and the API refuses that leaf. The
// capture pods are in the API's namespace and the API's Role may
// delete them, so the API deletes each one that was created before the
// compromise started, and the DaemonSet creates it again. A client pod
// can be in any namespace, so a person deletes those.
type apiCompromise struct {
	client    *apiclient.Client
	recorder  *events.Recorder
	namespace string
}

func (c apiCompromise) compromised(ctx context.Context, secret events.ObjectReference, started time.Time) (string, error) {
	client := c.client.WithContext(ctx)
	pods, err := apiclient.Get[corev1.PodList](client, "/api/v1/namespaces/"+c.namespace+"/pods?labelSelector="+
		url.QueryEscape(captureSelector))
	if err != nil {
		return "", fmt.Errorf("listing the capture pods: %w", err)
	}
	deleted := 0
	for _, pod := range pods.Items {
		if !pod.CreationTimestamp.Time.Before(started) {
			continue
		}
		err := client.RequestJSON(http.MethodDelete, "/api/v1/namespaces/"+c.namespace+"/pods/"+pod.Name, nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			return "", fmt.Errorf("deleting the capture pod %s: %w", pod.Name, err)
		}
		deleted++
	}
	c.recorder.Warning(secret, reasonCACompromiseRestartPods, fmt.Sprintf(
		"Each pod outside the DaemonSet audio-capture that projects the signer %s and was created before %s has a "+
			"certificate of the compromised CA, and audio-api refuses it. Delete each such pod, so that its controller "+
			"creates it again with a certificate of the new CA", apiSignerName, started.UTC().Format(time.RFC3339)))
	return fmt.Sprintf("audio-api deleted %d capture pods", deleted), nil
}

// apiSignerConfig is the configuration of the signer, apart from its
// sources, which Signer.Watch sets.
func apiSignerConfig(client *apiclient.Client, recorder *events.Recorder, namespace string,
	settings podcertificates.Settings, log io.Writer) podcertificates.Config {
	return podcertificates.Config{
		Client:               client,
		Recorder:             recorder,
		Log:                  log,
		Component:            apiComponent,
		SignerName:           apiSignerName,
		Namespace:            namespace,
		SecretName:           apiCASecret,
		CASubject:            apiSignerName + " CA",
		BundleLabel:          apiBundleLabel,
		BundleLabelValue:     "true",
		AnnotationPrefix:     apiCAAnnotationPrefix,
		CompromiseAnnotation: apiCompromiseAnnotation,
		Settings:             settings,
		Decide: apiDecision{namespace: namespace, mayUse: func(ctx context.Context, ns, account string) (bool, error) {
			return podcertificates.MayUse(ctx, client, apiSignerName, ns, account)
		}}.decide,
		Compromised: apiCompromise{client: client, recorder: recorder, namespace: namespace}.compromised,
	}
}

// signerCampaign competes for the Lease audio-api-signer, and runs the
// signer for each term that this replica holds it. A replica that does
// not hold the Lease still serves the API, from the CA that it reads
// from the Secret.
//
// A lost Lease ends only the term, and the replica competes again. The
// election's default ends the process, which would also end every open
// tap that the replica serves, for example when the API server is
// unreachable for longer than the renewal deadline during a restart of
// the control plane. The write guard already refuses each write of a
// term once the last renewal is older than the renewal deadline, so a
// signer that is still stopping cannot write after another replica
// takes the Lease.
type signerCampaign struct {
	lease     *rest.Config
	namespace string
	pod       string
	report    func(line string)
	// term runs the signer until ctx ends, and answers whether the
	// signer's writes have all returned, so that the Lease can be
	// released.
	term func(ctx context.Context, lead *election.Lead) (stopped bool)
}

func (c signerCampaign) run(ctx context.Context) error {
	for ctx.Err() == nil {
		term, lose := context.WithCancel(ctx)
		lead, err := election.Start(ctx, c.lease, election.Options{
			Name:      apiSignerLease,
			Namespace: c.namespace,
			Pod:       c.pod,
			Report:    c.report,
			Exit:      func(int) { lose() },
		})
		if errors.Is(err, election.ErrStopped) {
			lose()
			return nil
		}
		if err != nil {
			lose()
			return fmt.Errorf("competing for the Lease %s: %w", apiSignerLease, err)
		}
		stopped := c.term(term, lead)
		lost := ctx.Err() == nil
		lose()
		// After a loss the election has already ended. On a shutdown,
		// the Lease is released only when every write has returned, or
		// it expires.
		if !lost && stopped {
			lead.StepDown()
		}
	}
	return nil
}

// runSigner runs the signer in the leader of the Lease audio-api-signer
// until ctx ends.
func runSigner(ctx context.Context, watcher dynamic.Interface, namespace string, settings podcertificates.Settings) {
	lease, err := rest.InClusterConfig()
	if err != nil {
		fatal("reading the in-cluster configuration for the Lease %s: %v", apiSignerLease, err)
	}
	base, err := apiclient.InCluster(apiclient.InClusterOptions{Timeout: election.RequestTimeout})
	if err != nil {
		fatal("reading the in-cluster config for the signer: %v", err)
	}
	campaign := signerCampaign{
		lease:     lease,
		namespace: namespace,
		pod:       os.Getenv("POD_NAME"),
		report:    func(line string) { fmt.Fprintf(os.Stderr, "%s: %s\n", apiComponent, line) },
		term: func(term context.Context, lead *election.Lead) bool {
			client := base.WithWaitContext(term).WithWriteGuard(lead.MayWrite)
			recorder := events.New(context.Background(), client, apiComponent, events.Options{Log: os.Stderr})
			legacy := &legacyCAPublisher{client: client, namespace: namespace,
				report: func(line string) { fmt.Fprintf(os.Stderr, "%s: %s\n", apiComponent, line) }}
			config := apiSignerConfig(client, recorder, namespace, settings, os.Stderr)
			var signer *podcertificates.Signer
			config.Reports.CA = func(*podcertificates.CA, string) {
				if authority, err := signer.Authority(); err == nil {
					legacy.publish(authority.Trusted)
				}
			}
			signer = podcertificates.New(config)
			following := make(chan struct{})
			go func() {
				defer close(following)
				legacy.follow(term, watcher)
			}()
			watches := signer.Watch(term, watcher, nil)
			signer.Run(term)
			<-watches
			<-following
			shutdown, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
			defer cancel()
			if err := recorder.Shutdown(shutdown); err != nil {
				fmt.Fprintf(os.Stderr, "%s: the Event recorder of the signer did not shut down: %v\n", apiComponent, err)
				return false
			}
			return true
		},
	}
	if err := campaign.run(ctx); err != nil {
		fatal("%v", err)
	}
}
