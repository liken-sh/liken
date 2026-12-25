package main

import (
	"context"
	"fmt"
	"os"
	"time"

	apps "k8s.io/api/apps/v1"
	cert "k8s.io/api/certificates/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

const (
	peerSignerName = sqlite.Group + "/peer"
	nodeAccount    = "sqlite-operator-node"
)

// signerSettings reads the lifetimes, so that a test cluster can ask for
// short ones. A node that is off for weeks needs a leaf that is still valid.
func signerSettings(lookup func(string) string) (podcertificates.Settings, error) {
	settings := podcertificates.DefaultSettings()
	settings.LeafLifetime = 90 * 24 * time.Hour
	settings.CALifetime = 270 * 24 * time.Hour
	return podcertificates.ReadSettings(lookup, podcertificates.DefaultVariables, settings)
}

func (o *operator) peerSigner() *podcertificates.Signer {
	return podcertificates.New(podcertificates.Config{
		Client: o.client, Recorder: o.recorder, Log: os.Stderr, Component: component,
		SignerName: peerSignerName, Namespace: o.namespace, SecretName: "sqlite-peer-ca", CASubject: peerSignerName + " CA",
		BundleLabel: sqlite.Group + "/peer-ca", BundleLabelValue: "true",
		AnnotationPrefix: sqlite.Group + "/ca-", CompromiseAnnotation: sqlite.Group + "/compromised",
		CertificateReasonPrefix: "SQLite", // These Events are on the pods of others.
		Settings:                o.signing, Decide: o.decideLeaf,
		Compromised: func(_ context.Context, secret events.ObjectReference, started time.Time) (string, error) {
			message := fmt.Sprintf("Restart pods that project %s and started before %s to replace their certificates",
				peerSignerName, started.UTC().Format(time.RFC3339))
			o.recorder.Warning(secret, "CACompromiseRestartPods", message)
			return "Published the replacement peer CA", nil
		},
	})
}

func (o *operator) decideLeaf(_ context.Context, r *cert.PodCertificateRequest, pod *core.Pod) podcertificates.Decision {
	account := r.Spec.ServiceAccountName
	owner := meta.GetControllerOf(pod)
	if pod.Namespace != o.namespace || account != nodeAccount || owner == nil || owner.APIVersion != "apps/v1" || owner.Kind != "DaemonSet" || owner.Name != nodeAccount {
		return podcertificates.Deny("NotNodePod", "The pod does not belong to the sqlite-operator-node DaemonSet")
	}
	ds, ok := informer.Cached[apps.DaemonSet](o.agents, o.namespace+"/"+nodeAccount)
	if !ok {
		return podcertificates.Retry(fmt.Errorf("waiting for DaemonSet %s/%s", o.namespace, nodeAccount))
	}
	if ds.UID != owner.UID || ds.DeletionTimestamp != nil {
		return podcertificates.Deny("DaemonSetReplaced", "The pod belongs to a previous or terminating sqlite-operator-node DaemonSet")
	}
	return podcertificates.Issue(podcertificates.ServiceAccountLeaf(sqlite.Group, pod.Namespace, account, string(r.Spec.NodeName)+".sqlite-peer"))
}
