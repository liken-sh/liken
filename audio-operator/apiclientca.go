package main

// The API accepts a client certificate that the cluster's client CA
// signed, so a person can tap a Sink with the certificate in their
// kubeconfig. The API reads the user and groups from the certificate
// the same way the API server does, so the RBAC bindings that already
// name that person apply here unchanged. apicallers.go accepts the
// leaves of the signers too, and a caller with no certificate is
// authenticated by the TokenReview in tokenreview.go.

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"sync"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// The API server publishes the cluster's client CA as PEM in this
// ConfigMap, and rewrites it when the CA changes.
const (
	clientCANamespace = "kube-system"
	clientCAConfigMap = "extension-apiserver-authentication"
	clientCAKey       = "client-ca-file"
)

// clientAnchors are the certificates of the cluster's client CA. A load
// replaces them and never adds to them, so a handshake can keep using
// the list it got while a load runs.
type clientAnchors struct {
	mu    sync.RWMutex
	certs []*x509.Certificate
}

func (a *clientAnchors) set(certs []*x509.Certificate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.certs = certs
}

// current answers no certificate before the first load, so an early
// handshake accepts no kubeconfig certificate.
func (a *clientAnchors) current() []*x509.Certificate {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.certs
}

// load reads the ConfigMap once, at start, so the first handshake can
// verify a client certificate before the watch has delivered the
// ConfigMap. After that, the watch passes each change to adopt.
func (a *clientAnchors) load(client *apiclient.Client) error {
	published, err := apiclient.Get[configMap](client, configMapsPath(clientCANamespace)+"/"+clientCAConfigMap)
	if err != nil {
		return fmt.Errorf("reading the ConfigMap %s: %w", clientCAConfigMap, err)
	}
	return a.adopt(published)
}

// adopt replaces the list with every PEM certificate in the ConfigMap,
// because the key can hold more than one CA while the CA rotates. A nil
// published means the ConfigMap does not exist. On any error, the list
// keeps the certificates it had.
func (a *clientAnchors) adopt(published *configMap) error {
	if published == nil {
		return fmt.Errorf("the ConfigMap %s does not exist", clientCAConfigMap)
	}
	anchors := published.Data[clientCAKey]
	if anchors == "" {
		return fmt.Errorf("the ConfigMap %s has no %s", clientCAConfigMap, clientCAKey)
	}
	certs := parseCertificates([]byte(anchors))
	if len(certs) == 0 {
		return fmt.Errorf("the %s of the ConfigMap %s contains no PEM certificate",
			clientCAKey, clientCAConfigMap)
	}
	a.set(certs)
	return nil
}

// parseCertificates answers each certificate of the PEM text that
// parses, and skips any other block.
func parseCertificates(text []byte) []*x509.Certificate {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, text = pem.Decode(text)
		if block == nil {
			return certs
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
			certs = append(certs, cert)
		}
	}
}
