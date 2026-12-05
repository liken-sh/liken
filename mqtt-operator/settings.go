package main

// The operator's settings. The Deployment states them as environment
// variables, and the operator refuses to start with a value it cannot
// use, because a wrong value shows only later: the API server refuses a
// certificate under an hour, and a CA that expires before its
// certificates stops every client at once. kubernetes/podcertificates
// reads the settings of the CA and the certificates, with the names
// CA_KEY_TYPE, CA_LIFETIME, CERTIFICATE_LIFETIME, and BUNDLE_PROPAGATION.

import (
	"fmt"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// mosquittoImageVariable names the image that each broker runs.
const mosquittoImageVariable = "MOSQUITTO_IMAGE"

// settings are the values the operator read at start.
type settings struct {
	certificates   podcertificates.Settings
	mosquittoImage string
}

// defaultCertificateSettings are the package's defaults with a P-384 CA.
// Root plan 96 makes ML-DSA-87 the default only where every verifier
// checks it. Go's crypto/tls does not offer ML-DSA in its
// signature_algorithms, and OpenSSL refuses to present a chain that the
// client did not offer, so a Go client cannot connect to a broker whose
// certificate an ML-DSA CA signed. Go clients connect to these brokers,
// so the default is P-384. The mirror problem is Go 1.27 leaving ML-DSA
// out of the signature_algorithms_cert list of a CertificateRequest,
// which stops an OpenSSL client from presenting an ML-DSA leaf to a Go
// server; see https://go.dev/issue/82536.
func defaultCertificateSettings() podcertificates.Settings {
	s := podcertificates.DefaultSettings()
	s.CAKeyType = podcertificates.ECDSAP384
	return s
}

// readSettings reads each variable through lookup, and names the first
// variable whose value the operator cannot use.
func readSettings(lookup func(string) string) (settings, error) {
	var s settings
	s.mosquittoImage = lookup(mosquittoImageVariable)
	if s.mosquittoImage == "" {
		return s, fmt.Errorf("%s is not set; set it to the Mosquitto image that each broker runs", mosquittoImageVariable)
	}
	names := podcertificates.DefaultVariables
	var err error
	if s.certificates, err = podcertificates.ReadSettings(lookup, names, defaultCertificateSettings()); err != nil {
		return s, err
	}
	// The old CA signs until the propagation ends, and a certificate
	// ends no later than its CA. The old CA has a third of its lifetime
	// left when the rotation starts, and the API server refuses a
	// certificate shorter than an hour, so the propagation has to leave
	// the old CA at least that hour.
	c := s.certificates
	if c.CALifetime/3-c.BundlePropagation < podcertificates.MinimumLeafLifetime {
		return s, fmt.Errorf("%s is %s; it must end at least 1h before the old CA does, a third of %s (%s)",
			names.BundlePropagation, c.BundlePropagation, names.CALifetime, c.CALifetime)
	}
	return s, nil
}
