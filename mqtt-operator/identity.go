package main

// The operator's own client certificate. The operator connects to each
// managed Broker that runs a bridge, to read the state of its bridges,
// and the broker requires a certificate from the signer. A
// podCertificate volume in the operator's own pod would wait for a
// signature that only the running operator can make, so the operator
// signs a certificate for itself in memory, from the CA that signs
// every client, for its own ServiceAccount.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"time"
)

// operatorServiceAccount is the ServiceAccount of the operator's
// Deployment in deploy/rbac.yaml.
const operatorServiceAccount = "mqtt-operator"

// errNoCA is the error of a connection that starts before the
// authority has read or minted the CA.
var errNoCA = errors.New("the operator has not read the CA from its Secret yet")

// clientIdentity signs a new key for the operator, and answers it with
// the CAs that a broker's certificate can come from. Each connection
// gets a new certificate, so a connection after a CA rotation presents
// one from the new CA.
func (a *authority) clientIdentity(now time.Time) (tls.Certificate, *x509.CertPool, error) {
	a.mutex.Lock()
	signing, trusted := a.signing, a.trusted
	a.mutex.Unlock()
	if signing == nil {
		return tls.Certificate{}, nil, errNoCA
	}
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf, err := signCertificate(key.Public(), a.namespace, operatorServiceAccount, nil, a.settings.leafLifetime, signing, now)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	roots := x509.NewCertPool()
	for _, cert := range trusted {
		roots.AddCert(cert)
	}
	return tls.Certificate{Certificate: [][]byte{leaf.der}, PrivateKey: key}, roots, nil
}
