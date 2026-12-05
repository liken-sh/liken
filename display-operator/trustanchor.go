package main

// The CA objects that display-api leaves from earlier releases. A
// plugin and a media-api of the release before this one read the
// ConfigMap display-api-ca to verify the API's serving leaf, so the
// signer's leader writes the CAs of its bundles there for one release.
// The API created the Secrets display-api-tls and display-capture-server
// at run time, so removing them from the manifests does not delete them,
// and the signer's leader deletes them.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The old serving Secrets, and the key of the CA certificate in the
// ConfigMap, as the release before this one wrote them.
const (
	oldAPISecret     = "display-api-tls"
	oldCaptureSecret = "display-capture-server"
	trustAnchorMap   = "display-api-ca"
	caCertKey        = "ca.crt"
	caKeyKey         = "ca.key"
)

// objectMeta, Secret, and ConfigMap have only the fields that this
// program reads and writes.
type objectMeta struct {
	Name            string `json:"name"`
	Namespace       string `json:"namespace,omitempty"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

// Data is map[string][]byte because Secret data is base64 in JSON, and
// encoding/json encodes a []byte as base64.
type Secret struct {
	Metadata objectMeta        `json:"metadata"`
	Data     map[string][]byte `json:"data,omitempty"`
}

type ConfigMap struct {
	APIVersion string            `json:"apiVersion,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Metadata   objectMeta        `json:"metadata"`
	Data       map[string]string `json:"data,omitempty"`
}

func secretsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/secrets"
}

func configMapsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/configmaps"
}

// removeOldSecrets watches the serving Secrets that the API of an
// earlier release minted, and deletes each one whenever it exists, until
// ctx ends. The leader runs it, because during a rolling update a pod of
// the earlier release writes its Secrets again after a delete.
//
// A display-api-tls with no ca.key is a leaf that the owner brought,
// such as one from cert-manager, so the API leaves it, and the install
// guide says that the owner can delete it. A failure is logged, because
// the API serves without these Secrets, and the next change of the
// Secret tries again.
func removeOldSecrets(ctx context.Context, watcher dynamic.Interface, client *apiclient.Client, namespace string) {
	for _, name := range []string{oldAPISecret, oldCaptureSecret} {
		one := informer.One{Resource: secretResource, Namespace: namespace, Name: name, What: "the Secret " + name}
		informer.WatchOne(ctx, watcher, one, func(held *Secret) {
			switch {
			case held == nil:
			case name == oldAPISecret && len(held.Data[caKeyKey]) == 0:
				fmt.Printf("%s: the Secret %s has no %s, so it is a certificate that you supplied; the API no longer reads it, and you can delete it\n",
					apiComponent, oldAPISecret, caKeyKey)
			default:
				deleteSecret(ctx, client, namespace, name)
			}
		}, nil)
	}
}

func deleteSecret(ctx context.Context, client *apiclient.Client, namespace, name string) {
	err := client.WithContext(ctx).RequestJSON(http.MethodDelete, secretsPath(namespace)+"/"+name, nil, nil)
	switch {
	case err == nil:
		fmt.Printf("%s: deleted the Secret %s, which an earlier release wrote\n", apiComponent, name)
	case !errors.Is(err, apiclient.ErrNotFound):
		fmt.Fprintf(os.Stderr, "%s: deleting the Secret %s: %v\n", apiComponent, name, err)
	}
}

// trustAnchor writes the CA certificates into the ConfigMap. It watches
// the ConfigMap, so a signer round sends no request when the ConfigMap
// already contains the CAs, and a deleted or edited ConfigMap is written
// again at once. The leader runs it for its term.
type trustAnchor struct {
	client    *apiclient.Client
	namespace string

	mu sync.Mutex
	// wanted is the PEM text of the signer's CAs, and observed is the
	// ca.crt that the watch read last. seen is false until the watch
	// delivers the ConfigMap or its absence for the first time.
	wanted, observed string
	seen             bool
}

// publish writes the certificates into the ConfigMap when it does not
// already contain them. A failed write is logged and tried again at the
// next signer round or the next change of the ConfigMap.
func (a *trustAnchor) publish(ctx context.Context, trusted []*x509.Certificate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.wanted = string(podcertificates.EncodeCertificates(trusted...))
	a.restore(ctx)
}

// follow watches the ConfigMap and writes the CAs again when someone
// deletes or edits it, until ctx ends.
func (a *trustAnchor) follow(ctx context.Context, watcher dynamic.Interface) {
	one := informer.One{Resource: configMapResource, Namespace: a.namespace, Name: trustAnchorMap,
		What: "the ConfigMap " + trustAnchorMap}
	<-informer.WatchOne(ctx, watcher, one, func(current *ConfigMap) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.seen, a.observed = true, ""
		if current != nil {
			a.observed = current.Data[caCertKey]
		}
		a.restore(ctx)
	}, nil).Done()
}

// restore writes the wanted CAs when the ConfigMap differs from them.
// Before the watch has read the ConfigMap, ensureTrustAnchor reads it to
// compare. The caller holds mu.
func (a *trustAnchor) restore(ctx context.Context) {
	if a.wanted == "" || (a.seen && a.observed == a.wanted) {
		return
	}
	if err := ensureTrustAnchor(a.client.WithContext(ctx), a.namespace, trustAnchorMap, []byte(a.wanted)); err != nil {
		fmt.Fprintf(os.Stderr, "%s: writing the ConfigMap %s: %v\n", apiComponent, trustAnchorMap, err)
		return
	}
	a.observed = a.wanted
}

// ensureTrustAnchor writes the CA certificates, without the key, to a
// ConfigMap, so a client can read them with no access to Secrets.
func ensureTrustAnchor(c *apiclient.Client, namespace, configMapName string, caPEM []byte) error {
	path := configMapsPath(namespace) + "/" + configMapName
	held, err := apiclient.Get[ConfigMap](c, path)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return err
	}

	anchor := &ConfigMap{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   objectMeta{Name: configMapName, Namespace: namespace},
		Data:       map[string]string{caCertKey: string(caPEM)},
	}
	if held == nil {
		return writeObject(c, http.MethodPost, configMapsPath(namespace), anchor)
	}
	if held.Data[caCertKey] == string(caPEM) {
		return nil
	}
	anchor.Metadata.ResourceVersion = held.Metadata.ResourceVersion
	return writeObject(c, http.MethodPut, path, anchor)
}

func writeObject(c *apiclient.Client, method, path string, object any) error {
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	return c.RequestJSON(method, path, body, nil)
}
