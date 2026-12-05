package main

// display-api signs the PodCertificateRequests of the signer
// display.liken.sh/api with kubernetes/podcertificates. The kubelet of
// each display-capture pod asks it for the pod's serving leaf, and any
// other pod whose ServiceAccount may use the signer gets a client leaf.
// The signer runs in the replica that holds the Lease display-api-signer,
// because two signers would race on the CA's Secret and on each
// request's one status write.
//
// The API does not project its own signer. Its pod would wait for a
// signature that only the running API can make, so it signs its own leaf
// in memory (apiidentity.go).

import (
	"context"
	"errors"
	"fmt"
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

// The names of the signer, as kubernetes plan 01 lists them for every
// domain. The media signer is media-operator's, and display-api trusts
// its client leaves so that media-api can call this API.
const (
	signerName           = "display.liken.sh/api"
	signerDomain         = "display.liken.sh"
	caSecretName         = "display-api-ca"
	bundleLabel          = "display.liken.sh/api-ca"
	caAnnotationPrefix   = "display.liken.sh/ca-"
	compromiseAnnotation = "display.liken.sh/compromised"
	signerLease          = "display-api-signer"
	mediaSignerDomain    = "media.liken.sh"
)

// captureServiceAccount runs the display-capture DaemonSet, and
// captureSelector selects its pods.
const (
	captureServiceAccount = "display-capture"
	captureSelector       = "app=display-capture"
)

// captureServerName is the domain of the capture servers' leaves. The
// leaf of the capture pod on a node names <node>.display-capture.
const captureServerName = "display-capture"

// nodeServerName is the DNS name that the leaf of the capture pod on a
// node has, such as node-1.display-capture. The signer writes the node
// that the request names. The admission policy
// display-api-certificate-requests allows a request only from that
// node's kubelet, so a capture pod on one node cannot get the leaf of
// another.
func nodeServerName(node string) string {
	return node + "." + captureServerName
}

// reasonNotPermitted is the reason of a request whose ServiceAccount may
// not use the signer.
const reasonNotPermitted = "NotPermitted"

// reasonSignedInMemory is the reason of a request from display-api's own
// ServiceAccount. The API signs its own leaf in memory, and a projection
// of its own signer would wait for the API that it holds back.
const reasonSignedInMemory = "SignedInMemory"

// reasonCACompromiseRestartPods is the warning Event on the CA's Secret
// after a compromise, for the client pods that display-api did not build
// and cannot delete.
const reasonCACompromiseRestartPods = "CACompromiseRestartPods"

// decideLeaf answers the decision of each request whose pod passed the
// checks of the package, from chooseLeaf.
func decideLeaf(namespace string, mayUse func(ctx context.Context, namespace, serviceAccount string) (bool, error)) func(
	context.Context, *certificatesv1.PodCertificateRequest, *corev1.Pod) podcertificates.Decision {
	return func(ctx context.Context, request *certificatesv1.PodCertificateRequest, pod *corev1.Pod) podcertificates.Decision {
		leaf, reason, refusal, err := chooseLeaf(namespace, pod.Namespace, string(request.Spec.NodeName),
			request.Spec.ServiceAccountName, func() (bool, error) {
				return mayUse(ctx, pod.Namespace, request.Spec.ServiceAccountName)
			})
		switch {
		case err != nil:
			return podcertificates.Retry(err)
		case refusal != "":
			return podcertificates.Deny(reason, refusal)
		}
		return podcertificates.Issue(leaf)
	}
}

// chooseLeaf answers the leaf for a pod of the ServiceAccount in the
// namespace podNamespace, on the node, or the reason and the message of
// a refusal. The capture pods in the API's namespace get the serving
// leaf of their node without a review. display-api's own ServiceAccount
// gets none. Any other ServiceAccount gets a client leaf when mayUse
// answers that it may use the signer.
func chooseLeaf(namespace, podNamespace, node, serviceAccount string, mayUse func() (bool, error)) (
	leaf podcertificates.Leaf, reason, refusal string, err error) {
	if podNamespace == namespace {
		switch serviceAccount {
		case captureServiceAccount:
			return podcertificates.ServiceAccountLeaf(signerDomain, namespace, captureServiceAccount,
				nodeServerName(node)), "", "", nil
		case apiServiceName:
			return podcertificates.Leaf{}, reasonSignedInMemory, fmt.Sprintf(
				"display-api signs its own leaf in memory, so the ServiceAccount %s/%s gets no leaf of the signer %s; remove its podCertificate projection",
				namespace, apiServiceName, signerName), nil
		}
	}
	allowed, err := mayUse()
	if err != nil {
		return podcertificates.Leaf{}, "", "", fmt.Errorf("asking whether %s/%s may use the signer: %w", podNamespace, serviceAccount, err)
	}
	if !allowed {
		return podcertificates.Leaf{}, reasonNotPermitted, fmt.Sprintf(
			"The ServiceAccount %s/%s may not use the signer %s; bind it to the ClusterRole display-api-client",
			podNamespace, serviceAccount, signerName), nil
	}
	return podcertificates.ServiceAccountLeaf(signerDomain, podNamespace, serviceAccount), "", "", nil
}

// signerConfig is the signer of display.liken.sh/api. client writes
// only while this replica holds the Lease.
func signerConfig(client *apiclient.Client, recorder *events.Recorder, namespace string,
	settings podcertificates.Settings) podcertificates.Config {
	return podcertificates.Config{
		Client:               client,
		Recorder:             recorder,
		Log:                  os.Stderr,
		Component:            apiComponent,
		SignerName:           signerName,
		Namespace:            namespace,
		SecretName:           caSecretName,
		CASubject:            signerName + " CA",
		BundleLabel:          bundleLabel,
		BundleLabelValue:     "true",
		AnnotationPrefix:     caAnnotationPrefix,
		CompromiseAnnotation: compromiseAnnotation,
		Settings:             settings,
		Decide: decideLeaf(namespace, func(ctx context.Context, namespace, serviceAccount string) (bool, error) {
			return podcertificates.MayUse(ctx, client, signerName, namespace, serviceAccount)
		}),
		Compromised: func(ctx context.Context, secret events.ObjectReference, started time.Time) (string, error) {
			return restartAfterCompromise(ctx, client, recorder, namespace, secret, started)
		},
	}
}

// restartAfterCompromise deletes each display-capture pod that was
// created before the compromise started, because each one can present a
// leaf from the compromised CA until the kubelet refreshes it. The
// DaemonSet creates each pod again, and its new leaf comes from the new
// CA. A client pod of another owner cannot be deleted from here, so a
// warning Event on the Secret tells a person to restart them.
func restartAfterCompromise(ctx context.Context, client *apiclient.Client, recorder *events.Recorder, namespace string,
	secret events.ObjectReference, started time.Time) (string, error) {
	pods, err := apiclient.Get[corev1.PodList](client.WithContext(ctx),
		"/api/v1/namespaces/"+namespace+"/pods?labelSelector="+url.QueryEscape(captureSelector))
	if err != nil {
		return "", fmt.Errorf("listing the display-capture pods: %w", err)
	}
	deleted := 0
	for _, pod := range pods.Items {
		if !pod.CreationTimestamp.Time.Before(started) || pod.DeletionTimestamp != nil {
			continue
		}
		err := client.WithContext(ctx).RequestJSON(http.MethodDelete, "/api/v1/namespaces/"+namespace+"/pods/"+pod.Name, nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			return "", fmt.Errorf("deleting the display-capture pod %s: %w", pod.Name, err)
		}
		deleted++
	}
	recorder.Warning(secret, reasonCACompromiseRestartPods, fmt.Sprintf(
		"Each pod outside %s that projects the signer %s keeps a leaf from the compromised CA until the kubelet refreshes it. Delete each such pod, so that it starts with a leaf from the new CA",
		captureServiceAccount, signerName))
	return fmt.Sprintf("Deleted %d display-capture pods that were created before the compromise.", deleted), nil
}

// leaseHolder is one campaign for the signer's Lease, as election.Lead
// runs it.
type leaseHolder interface {
	Run()
	Await(stop context.Context) bool
	MayWrite() error
	StepDown()
}

// campaign runs lead while this process holds the Lease, and campaigns
// again each time it loses the Lease, until ctx ends. lead answers
// whether every write of its term has returned. A lost Lease ends
// only the term: the API keeps serving its open streams, and a short
// outage of the API server does not restart the pod. elect builds a
// campaign whose lost function the election calls when the Lease is
// lost, in place of an exit of the process.
func campaign(ctx context.Context, elect func(lost func()) (leaseHolder, error),
	lead func(term context.Context, held leaseHolder) bool) error {
	for ctx.Err() == nil {
		term, end := context.WithCancel(ctx)
		held, err := elect(end)
		if err != nil {
			end()
			return err
		}
		held.Run()
		if !held.Await(ctx) {
			end()
			return nil
		}
		flushed := lead(term, held)
		<-term.Done()
		end()
		if ctx.Err() != nil {
			// The Lease is released only when every write of the term has
			// returned. Otherwise it expires.
			if flushed {
				held.StepDown()
			}
			return nil
		}
		fmt.Fprintf(os.Stderr, "%s: lost the Lease %s, so this replica stopped signing and campaigns again\n", apiComponent, signerLease)
	}
	return nil
}

// runSigner campaigns for the signer's Lease. While it holds the Lease
// it runs the signer, keeps the CAs in the ConfigMap, and deletes the
// Secrets of an earlier release. Each term has its own client, guarded
// by the Lease, and its own Event recorder on that client, so no write
// and no Event of a term reaches the API server after the Lease is lost.
func runSigner(ctx context.Context, lease *rest.Config, watcher dynamic.Interface, client *apiclient.Client,
	namespace, pod string, settings podcertificates.Settings) {
	elect := func(lost func()) (leaseHolder, error) {
		return election.New(lease, election.Options{
			Name: signerLease, Namespace: namespace, Pod: pod,
			Report: func(line string) { fmt.Fprintf(os.Stderr, "%s: %s\n", apiComponent, line) },
			Exit:   func(int) { lost() },
		})
	}
	err := campaign(ctx, elect, func(term context.Context, held leaseHolder) bool {
		guarded := client.WithWaitContext(term).WithWriteGuard(held.MayWrite)
		recorder := events.New(context.Background(), guarded, apiComponent, events.Options{Log: os.Stderr})
		removeOldSecrets(term, watcher, guarded, namespace)
		anchor := &trustAnchor{client: guarded, namespace: namespace}
		go anchor.follow(term, watcher)
		config := signerConfig(guarded, recorder, namespace, settings)
		var signer *podcertificates.Signer
		// The signer records its authority before it reports the CA, so
		// the report reads the CAs of the round that just ended.
		config.Reports.CA = func(*podcertificates.CA, string) {
			if authority, err := signer.Authority(); err == nil {
				anchor.publish(term, authority.Trusted)
			}
		}
		signer = podcertificates.New(config)
		watched := signer.Watch(term, watcher, nil)
		signer.Run(term)
		<-watched
		shutdown, cancel := context.WithTimeout(context.Background(), events.ShutdownTimeout)
		defer cancel()
		if err := recorder.Shutdown(shutdown); err != nil {
			fmt.Fprintf(os.Stderr, "%s: the Event recorder of the signer did not shut down: %v\n", apiComponent, err)
			return false
		}
		return true
	})
	if err != nil {
		fatal("the election for the Lease %s: %v", signerLease, err)
	}
}
