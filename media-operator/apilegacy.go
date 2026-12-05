package main

// The objects of the release before the media signer. A plugin and a
// media-api of that release read the ConfigMap media-api-ca to verify
// media-api's serving leaf, so for one release media-api still writes
// the CAs of its signer into that ConfigMap. The release after this one
// deletes the ConfigMap. The Secret media-api-tls held the CA and the
// serving leaf that media-api minted itself, and media-api deletes it
// at start.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

const (
	legacyCAConfigMapName = "media-api-ca"
	legacyCAKey           = "ca.crt"
	oldServingSecretName  = "media-api-tls"
	oldServingCAKeyKey    = "ca.key"
)

func configMapsPath(namespace string) string { return podPrefix + namespace + "/configmaps" }

func secretsPath(namespace string) string { return podPrefix + namespace + "/secrets" }

// deleteOldServingSecret deletes the Secret media-api-tls when it has
// ca.key, which shows that media-api minted it. A Secret with no ca.key
// is a pair that the owner brought, and media-api leaves it for the
// owner to delete.
func deleteOldServingSecret(client *apiclient.Client, namespace string) error {
	var secret struct {
		Data map[string][]byte `json:"data"`
	}
	path := secretsPath(namespace) + "/" + oldServingSecretName
	err := client.RequestJSON(http.MethodGet, path, nil, &secret)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the Secret %s/%s: %w", namespace, oldServingSecretName, err)
	}
	if len(secret.Data[oldServingCAKeyKey]) == 0 {
		return nil
	}
	err = client.RequestJSON(http.MethodDelete, path, nil, nil)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return fmt.Errorf("deleting the Secret %s/%s: %w", namespace, oldServingSecretName, err)
	}
	return nil
}

// legacyCAPublisher writes the signer's CAs into the ConfigMap
// media-api-ca. It watches the ConfigMap, so a signer round sends no
// request when the ConfigMap already contains the CAs, and a deleted or
// edited ConfigMap is written again at once.
type legacyCAPublisher struct {
	client    *apiclient.Client
	namespace string
	report    func(line string)

	mutex sync.Mutex
	// wanted is the PEM text of the signer's CAs, and observed is the
	// ca.crt that the watch read last. seen is false until the watch
	// delivers the ConfigMap or its absence for the first time.
	wanted, observed string
	seen             bool
}

// publish writes the certificates into the ConfigMap when it does not
// already contain them. A failed write is reported and tried again at
// the next signer round or the next change to the ConfigMap.
func (p *legacyCAPublisher) publish(certificates []*x509.Certificate) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.wanted = string(podcertificates.EncodeCertificates(certificates...))
	p.restore()
}

// follow watches the ConfigMap and writes the signer's CAs again when
// someone deletes or edits it. It returns when ctx ends.
func (p *legacyCAPublisher) follow(ctx context.Context, watcher dynamic.Interface) {
	configMap := informer.One{Resource: configMapResource, Namespace: p.namespace, Name: legacyCAConfigMapName,
		What: "the ConfigMap " + p.namespace + "/" + legacyCAConfigMapName}
	<-informer.WatchOne(ctx, watcher, configMap, func(current *ConfigMap) {
		p.mutex.Lock()
		defer p.mutex.Unlock()
		p.seen, p.observed = true, ""
		if current != nil {
			p.observed = current.Data[legacyCAKey]
		}
		p.restore()
	}, nil).Done()
}

// restore writes the wanted CAs when the ConfigMap differs from them.
// Before the watch has read the ConfigMap, write reads it to compare.
// The caller holds the mutex.
func (p *legacyCAPublisher) restore() {
	if p.wanted == "" || (p.seen && p.observed == p.wanted) {
		return
	}
	if err := p.write(p.wanted); err != nil {
		p.report(fmt.Sprintf("%s: writing the ConfigMap %s/%s: %v", apiComponent, p.namespace, legacyCAConfigMapName, err))
		return
	}
	p.observed = p.wanted
}

func (p *legacyCAPublisher) write(text string) error {
	path := configMapsPath(p.namespace)
	existing := &ConfigMap{}
	err := p.client.RequestJSON(http.MethodGet, path+"/"+legacyCAConfigMapName, nil, existing)
	method := http.MethodPut
	if errors.Is(err, apiclient.ErrNotFound) {
		method = http.MethodPost
		existing = &ConfigMap{Metadata: ObjectMeta{Name: legacyCAConfigMapName, Namespace: p.namespace}}
	} else if err != nil {
		return err
	}
	if existing.Data[legacyCAKey] == text {
		return nil
	}
	existing.APIVersion, existing.Kind = podAPIVersion, "ConfigMap"
	existing.Data = map[string]string{legacyCAKey: text}
	// A ConfigMap has no value that JSON cannot encode.
	body, _ := json.Marshal(existing)
	if method == http.MethodPut {
		path += "/" + legacyCAConfigMapName
	}
	return p.client.RequestJSON(method, path, body, nil)
}
