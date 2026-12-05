package main

// Each capture pod serves its taps with mutual TLS, because a
// microphone's sound must not cross the pod network unencrypted, and
// only audio-api may ask for it. The kubelet writes the pod's key and
// leaf from a podCertificate projection of the signer
// audio.liken.sh/api, and the CAs of that signer from a
// clusterTrustBundle projection. The pod does not start until the
// kubelet has the leaf, so the listener never serves without one.
// kubernetes/podtls reads both files at each handshake, so a leaf that
// the kubelet refreshes or a CA that rotates applies to the next
// handshake.
//
// The listener requires a client certificate. It accepts only a chain to
// a CA of the signer whose URI SAN names the ServiceAccount audio-api in
// the pod's own namespace. Any other client is refused in the handshake,
// before a route runs. The API authorized the caller before it
// forwarded the request, so the capture pod checks only who forwarded
// it.

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// The paths of the projected volume in deploy/capture.yaml.
const (
	captureCredentialsVariable = "CAPTURE_CREDENTIALS_FILE"
	captureTrustVariable       = "CAPTURE_TRUST_FILE"
	captureCredentialsFile     = "/var/run/secrets/audio.liken.sh/api/credentials.pem"
	captureTrustFile           = "/var/run/secrets/audio.liken.sh/api/ca.pem"
)

// captureTLSConfig is the configuration of a capture pod's listener.
// credentials reads the pod's key and leaf, and trust the signer's CAs.
// namespace is the namespace of the pod and of audio-api.
func captureTLSConfig(settings podtls.Settings, credentials func() (*tls.Certificate, error),
	trust func() (*x509.CertPool, error), namespace string) *tls.Config {
	caller := podcertificates.ServiceAccountURI(signerDomain, namespace, apiServiceAccount)
	config := settings.ServerConfig(credentials, trust, tls.RequireAndVerifyClientCert)
	perHandshake := config.GetConfigForClient
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		handshake, err := perHandshake(hello)
		if err != nil {
			return nil, err
		}
		handshake.VerifyConnection = func(state tls.ConnectionState) error {
			return onlyCaller(state, caller)
		}
		return handshake, nil
	}
	return config
}

// onlyCaller refuses a client whose verified leaf does not name caller
// as its one URI SAN. The handshake verified the chain before it calls
// this, so the leaf is the first certificate of a verified chain.
func onlyCaller(state tls.ConnectionState, caller string) error {
	if len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) == 0 {
		return fmt.Errorf("the client sent no certificate that a CA of %s signed", apiSignerName)
	}
	leaf := state.VerifiedChains[0][0]
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != caller {
		return fmt.Errorf("the client's leaf names %v, and the capture pod accepts only %s", leaf.URIs, caller)
	}
	return nil
}

// credentialsReporting answers two readers of the credentials. Each
// read sets audio_capture_ready. handshake is for the TLS listener, and
// a handshake that has no leaf to present counts as a failure with the
// reason certificate. probe is for /readyz, and counts nothing, because
// the kubelet probes on a timer and a failed tap is what the counter
// records.
func credentialsReporting(read func() (*tls.Certificate, error), readings *captureMetrics) (
	handshake func() (*tls.Certificate, error), probe func() bool) {
	handshake = func() (*tls.Certificate, error) {
		certificate, err := read()
		readings.readiness(err == nil)
		if err != nil {
			readings.failed(failureCertificate)
		}
		return certificate, err
	}
	probe = func() bool {
		_, err := read()
		readings.readiness(err == nil)
		return err == nil
	}
	return handshake, probe
}
