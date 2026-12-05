package main

// The broker that a bus client dials. Its address is a URL: mqtts:// for
// a broker with TLS, and mqtt:// for one in plaintext. A managed Broker
// of mqtt-operator has an mqtts:// address and asks each client for a
// certificate from the signer mqtt.liken.sh/client.
//
// A client reads its certificate and key at each handshake, and its CA
// at each connection, because the kubelet renews the certificate and the
// CA rotates while the client runs. The client keeps no TLS session
// between connections, so each handshake presents the current
// certificate.

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
)

// The files that the kubelet writes into each client pod: the
// podCertificate volume at certificateDirectory and the
// clusterTrustBundle volume at trustDirectory. The paths are fixed, so
// every client of the bus, in any image, reads the same files.
const (
	certificateDirectory = "/var/run/mqtt/certificate"
	trustDirectory       = "/var/run/mqtt/trust"
	certificateFile      = certificateDirectory + "/tls.crt"
	keyFile              = certificateDirectory + "/tls.key"
	trustFile            = trustDirectory + "/ca.crt"
)

// The ports of each scheme when the URL names none. IANA registered 8883
// for MQTT over TLS.
var defaultBusPorts = map[string]string{"mqtt": "1883", "mqtts": "8883"}

// busTarget is one broker: its URL, the host and port to dial, and the
// TLS settings of an mqtts:// address. tls is nil for mqtt://.
type busTarget struct {
	address string
	dial    string
	tls     *busTLS
}

// busTLS reads the client's certificate and the CAs that it trusts.
// certificate runs at each handshake. roots runs at each connection, and
// a nil pool means the CAs of the image.
type busTLS struct {
	serverName  string
	certificate func() (*tls.Certificate, error)
	roots       func() (*x509.CertPool, error)
}

// errBusAddress is the error of a value that is not an mqtt:// or
// mqtts:// URL with a host.
var errBusAddress = errors.New("the bus address is not an mqtt:// or mqtts:// URL with a host")

// parseBusAddress reads a URL such as mqtts://bus.liken-system.svc:8883.
// For mqtts://, the client presents the certificate in the pod's files
// and trusts the CA in trustFile, or the CAs of the image when the pod
// has no trust volume.
func parseBusAddress(address string) (*busTarget, error) {
	return parseBusAddressWith(address, filePair(certificateFile, keyFile), fileRoots(trustFile))
}

// parseBusAddressWith is parseBusAddress with the readers of the
// certificate and the CAs, for the operator, which reads its CAs from
// the API server.
func parseBusAddressWith(address string, certificate func() (*tls.Certificate, error), roots func() (*x509.CertPool, error)) (*busTarget, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %v", errBusAddress, address, err)
	}
	port, known := defaultBusPorts[parsed.Scheme]
	switch {
	case !known:
		return nil, fmt.Errorf("%w: %q has the scheme %q", errBusAddress, address, parsed.Scheme)
	case parsed.Hostname() == "":
		return nil, fmt.Errorf("%w: %q has no host", errBusAddress, address)
	case parsed.User != nil, parsed.Path != "", parsed.RawQuery != "", parsed.Fragment != "":
		return nil, fmt.Errorf("%w: %q has a user, a path, a query, or a fragment, and the bus takes only a host and a port", errBusAddress, address)
	}
	if parsed.Port() != "" {
		port = parsed.Port()
	}
	target := &busTarget{address: address, dial: net.JoinHostPort(parsed.Hostname(), port)}
	if parsed.Scheme == "mqtts" {
		target.tls = &busTLS{serverName: parsed.Hostname(), certificate: certificate, roots: roots}
	}
	return target, nil
}

// config builds the TLS settings of one connection. It reads the CAs
// now, and the certificate during the handshake. Go's crypto/tls offers
// the hybrid key exchange X25519MLKEM768 first by default, so the
// settings name no groups, and the broker's own list decides.
//
// The minimum is TLS 1.2, because an external broker can have an older
// TLS. A managed Broker refuses a version below its own
// spec.tls.minimumVersion.
func (t *busTLS) config() (*tls.Config, error) {
	roots, err := t.roots()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		ServerName: t.serverName,
		RootCAs:    roots,
		MinVersion: tls.VersionTLS12,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return t.certificate()
		},
	}, nil
}

// filePair returns the reader of the certificate and the key that the
// kubelet wrote. A broker that asks for no certificate never calls it.
func filePair(certificate, key string) func() (*tls.Certificate, error) {
	return func() (*tls.Certificate, error) {
		pair, err := tls.LoadX509KeyPair(certificate, key)
		if err != nil {
			return nil, fmt.Errorf("reading the client certificate: %w", err)
		}
		return &pair, nil
	}
}

// fileRoots returns the reader of the CAs in a file. A pod has no trust
// volume when its Broker is external and names no CA, and the client
// then checks the broker against the CAs of its image. The choice
// depends on the volume's directory, and not on the file. A read that
// finds no file in a mounted volume fails, and the client dials again
// after its wait, so a pod with a trust volume never trusts the CAs of
// its image.
func fileRoots(path string) func() (*x509.CertPool, error) {
	return func() (*x509.CertPool, error) {
		bundle, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			if _, mounted := os.Stat(filepath.Dir(path)); errors.Is(mounted, fs.ErrNotExist) {
				return nil, nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("reading the broker's CA: %w", err)
		}
		return poolOf(bundle, path)
	}
}

// poolOf parses a PEM bundle of CA certificates. source names where the
// bundle came from, for the error.
func poolOf(bundle []byte, source string) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(bundle) {
		return nil, fmt.Errorf("%s contains no PEM certificate", source)
	}
	return pool, nil
}
