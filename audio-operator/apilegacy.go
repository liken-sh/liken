package main

// The objects of the release before the signer. That release minted its
// own CA and kept it, with the API's leaf, in the Secret audio-api-tls.
// It wrote the capture pods' leaf into the Secret audio-capture-server,
// and published the CA in the ConfigMap audio-api-ca.
//
// The API created these objects at run time, so the manifests do not
// delete them. The API deletes both Secrets when it starts. It deletes
// audio-api-tls only when the Secret contains ca.key, because a Secret
// without one is a leaf that the owner brought, such as one from
// cert-manager, and a controller of the owner would write it again.
// The API does not read that Secret, and the install guide tells the
// owner to delete it.
//
// For one release, the leader also writes the CAs of the signer into the
// ConfigMap audio-api-ca. A kubectl liken audio plugin and a media-api
// of the older release read the CA from it to check the API's leaf.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/informer"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

const (
	legacyTLSSecret     = "audio-api-tls"
	legacyCaptureSecret = "audio-capture-server"
	legacyCAConfigMap   = "audio-api-ca"
	legacyCAKey         = "ca.crt"
	legacyCAKeyFile     = "ca.key"
)

// configMap is the part of a ConfigMap that the API reads and writes.
type configMap struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   EndpointMeta      `json:"metadata"`
	Data       map[string]string `json:"data,omitempty"`
}

// secret is the part of a Secret that the API reads.
type secret struct {
	Data map[string]string `json:"data,omitempty"`
}

func configMapsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/configmaps"
}

func secretsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/secrets"
}

// deleteLegacySecrets deletes the Secrets of the older release. A
// Secret that does not exist is no error.
func deleteLegacySecrets(client *apiclient.Client, namespace string) error {
	held, err := apiclient.Get[secret](client, secretsPath(namespace)+"/"+legacyTLSSecret)
	switch {
	case errors.Is(err, apiclient.ErrNotFound):
	case err != nil:
		return fmt.Errorf("reading the Secret %s: %w", legacyTLSSecret, err)
	case held.Data[legacyCAKeyFile] != "":
		if err := deleteObject(client, secretsPath(namespace)+"/"+legacyTLSSecret); err != nil {
			return fmt.Errorf("deleting the Secret %s: %w", legacyTLSSecret, err)
		}
	}
	if err := deleteObject(client, secretsPath(namespace)+"/"+legacyCaptureSecret); err != nil {
		return fmt.Errorf("deleting the Secret %s: %w", legacyCaptureSecret, err)
	}
	return nil
}

func deleteObject(client *apiclient.Client, path string) error {
	err := client.RequestJSON(http.MethodDelete, path, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// legacyCAPublisher writes the signer's CAs into the ConfigMap
// audio-api-ca. Only the leader runs it, from each CA round of the
// signer, so the replicas do not race on the write. It watches the
// ConfigMap, so a round sends no request when the ConfigMap already
// contains the CAs, and a deleted or edited ConfigMap is written again
// at once.
type legacyCAPublisher struct {
	client    *apiclient.Client
	namespace string
	report    func(line string)

	mu sync.Mutex
	// wanted is the PEM text of the signer's CAs, and observed is the
	// ca.crt that the watch read last. seen is false until the watch
	// delivers the ConfigMap or its absence for the first time.
	wanted, observed string
	seen             bool
}

// publish writes the CAs into the ConfigMap when it does not already
// contain them. A failed write is reported, and tried again at the
// next CA round or the next change to the ConfigMap.
func (p *legacyCAPublisher) publish(certificates []*x509.Certificate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wanted = string(podcertificates.EncodeCertificates(certificates...))
	p.restore()
}

// follow watches the ConfigMap until ctx ends.
func (p *legacyCAPublisher) follow(ctx context.Context, watcher dynamic.Interface) {
	held := informer.One{Resource: configMapResource, Namespace: p.namespace, Name: legacyCAConfigMap,
		What: "the ConfigMap " + p.namespace + "/" + legacyCAConfigMap}
	<-informer.WatchOne(ctx, watcher, held, p.observe, nil).Done()
}

// observe takes the ConfigMap that the watch read, or nil when it does
// not exist, and writes the CAs again when it differs from them.
func (p *legacyCAPublisher) observe(current *configMap) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen, p.observed = true, ""
	if current != nil {
		p.observed = current.Data[legacyCAKey]
	}
	p.restore()
}

// restore writes the wanted CAs when the ConfigMap differs from them.
// Before the watch has read the ConfigMap, write reads it to compare.
// The caller holds mu.
func (p *legacyCAPublisher) restore() {
	if p.wanted == "" || (p.seen && p.observed == p.wanted) {
		return
	}
	if err := p.write(p.wanted); err != nil {
		p.report(fmt.Sprintf("writing the ConfigMap %s/%s: %v", p.namespace, legacyCAConfigMap, err))
		return
	}
	p.observed = p.wanted
}

func (p *legacyCAPublisher) write(anchors string) error {
	path := configMapsPath(p.namespace) + "/" + legacyCAConfigMap
	held, err := apiclient.Get[configMap](p.client, path)
	method := http.MethodPut
	switch {
	case errors.Is(err, apiclient.ErrNotFound):
		method, path = http.MethodPost, configMapsPath(p.namespace)
	case err != nil:
		return fmt.Errorf("reading the ConfigMap: %w", err)
	case held.Data[legacyCAKey] == anchors:
		return nil
	}
	// A ConfigMap has no value that JSON cannot encode.
	body, _ := json.Marshal(&configMap{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   EndpointMeta{Name: legacyCAConfigMap},
		Data:       map[string]string{legacyCAKey: anchors},
	})
	return p.client.RequestJSON(method, path, body, nil)
}
