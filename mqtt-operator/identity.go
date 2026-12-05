package main

// The operator's own client certificate. The operator connects to each
// managed Broker that runs a bridge, to read the state of its bridges,
// and the broker requires a certificate from the signer. A
// podCertificate volume in the operator's own pod would wait for a
// signature that only the running operator can make, so the operator
// signs a certificate for itself in memory, from the CA that signs
// every client, for its own ServiceAccount.

import (
	"crypto/tls"
	"crypto/x509"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// operatorServiceAccount is the ServiceAccount of the operator's
// Deployment in deploy/rbac.yaml.
const operatorServiceAccount = "mqtt-operator"

// clientIdentity answers a function that signs a new key for the
// operator, and answers it with the CAs that a broker's certificate can
// come from. Each connection gets a new certificate, so a connection
// after a CA rotation presents one from the new CA. The function
// answers podcertificates.ErrNoCA until the signer has read or minted
// the CA.
func clientIdentity(signer *podcertificates.Signer, namespace string, leafLifetime time.Duration) func(time.Time) (tls.Certificate, *x509.CertPool, error) {
	return func(now time.Time) (tls.Certificate, *x509.CertPool, error) {
		authority, err := signer.Authority()
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		leaf := podcertificates.ServiceAccountLeaf(identityDomain, namespace, operatorServiceAccount)
		certificate, err := authority.Identity(leaf, leafLifetime, now)
		if err != nil {
			return tls.Certificate{}, nil, err
		}
		return certificate, authority.Pool(), nil
	}
}
