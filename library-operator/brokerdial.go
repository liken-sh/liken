package main

// A client's connection to a Broker of mqtt-operator (its plan 03). The
// operator names the broker as a URL: mqtts:// for a broker with TLS, and
// mqtt:// for a broker in plaintext. Over mqtts://, the client checks the
// broker's certificate against the broker's CA and presents a certificate
// of its own, which the kubelet requests from the signer
// mqtt.liken.sh/client and writes into the pod's projected volume.
//
// The kubelet renews the certificate and the CA can rotate while a client
// runs, so the client reads the certificate and its key again at each
// handshake, and the CA again at each connection. Each pod reads the same
// fixed paths, which the operator mounts.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"time"
)

// The paths of a client's certificate, its key, and the broker's CA, in
// each pod that connects over mqtts://.
const (
	brokerCertificateDir = "/var/run/mqtt/certificate"
	brokerTrustDir       = "/var/run/mqtt/trust"
	brokerCertificate    = brokerCertificateDir + "/tls.crt"
	brokerKey            = brokerCertificateDir + "/tls.key"
	brokerTrust          = brokerTrustDir + "/ca.crt"
)

// The ports of a URL that names none: 1883 for MQTT, and 8883 for MQTT
// over TLS, which IANA assigns.
const (
	mqttPort  = "1883"
	mqttsPort = "8883"
)

// brokerURL is a broker's address, parsed.
type brokerURL struct {
	secure bool
	// host is the name in the URL, which the broker's certificate must
	// have.
	host string
	// hostPort is what the client dials.
	hostPort string
}

// parseBrokerURL refuses a value that is not an mqtt:// or mqtts:// URL.
// A bare host and port, the form of the variable before the operator
// named a Broker, is refused too, because the client cannot tell whether
// that broker expects TLS.
func parseBrokerURL(value string) (brokerURL, error) {
	parsed, err := url.Parse(value)
	if err != nil {
		return brokerURL{}, fmt.Errorf("the broker address %q is not a URL: %w", value, err)
	}
	port := ""
	switch parsed.Scheme {
	case "mqtt":
		port = mqttPort
	case "mqtts":
		port = mqttsPort
	default:
		return brokerURL{}, fmt.Errorf("the broker address %q is not an mqtt:// or mqtts:// URL", value)
	}
	// A broker URL names a host and a port alone. A client would ignore a
	// user, a path, a query, or a fragment, so a value with one is refused
	// rather than read as something it does not say.
	if (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery ||
		parsed.Fragment != "" || parsed.User != nil {
		return brokerURL{}, fmt.Errorf("the broker address %q has a user, path, query, or fragment, and a broker URL has a host and a port alone", value)
	}
	host := parsed.Hostname()
	if host == "" {
		return brokerURL{}, fmt.Errorf("the broker address %q has no host", value)
	}
	if parsed.Port() != "" {
		port = parsed.Port()
	}
	return brokerURL{secure: parsed.Scheme == "mqtts", host: host, hostPort: net.JoinHostPort(host, port)}, nil
}

// busHandshakeTimeout bounds the TLS handshake and the wait for the
// CONNACK. A peer that accepts the TCP connection and then sends nothing
// would otherwise hold a pod's dial until the pod ends, because a pod's
// context ends only at shutdown.
const busHandshakeTimeout = 30 * time.Second

// brokerDialer opens one connection to a broker, with TLS when its URL is
// mqtts://.
type brokerDialer struct {
	address string
	// The files of the client's certificate and its key.
	certificate, key string
	// roots answers the CAs that the broker's certificate must chain to.
	// A nil pool is the CAs of the image, for an external broker that
	// names no CA.
	roots func(context.Context) (*x509.CertPool, error)
	// network opens the connection that TLS runs on. Nil is TCP. A test
	// gives a pipe.
	network func(ctx context.Context, address string) (net.Conn, error)
}

// podBrokerDialer is the dialer of a pod's client, which reads the CA
// from the file that the kubelet writes from the broker's
// ClusterTrustBundle.
func podBrokerDialer(address string) brokerDialer {
	return brokerDialer{address: address, certificate: brokerCertificate, key: brokerKey,
		roots: trustFileRoots(brokerTrust)}
}

func (d brokerDialer) dial(ctx context.Context) (net.Conn, error) {
	target, err := parseBrokerURL(d.address)
	if err != nil {
		return nil, err
	}
	network := d.network
	if network == nil {
		network = func(ctx context.Context, address string) (net.Conn, error) {
			dialer := &net.Dialer{}
			return dialer.DialContext(ctx, "tcp", address)
		}
	}
	conn, err := network(ctx, target.hostPort)
	if err != nil || !target.secure {
		return conn, err
	}
	roots, err := d.roots(ctx)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("reading the CA of the broker %s: %w", d.address, err)
	}
	// Go's crypto/tls offers X25519MLKEM768 first, the hybrid key
	// exchange that a managed broker prefers. TLS 1.2 is the floor,
	// because an external broker can have an older TLS. A managed broker
	// refuses less than its own spec.tls.minimumVersion.
	secured := tls.Client(conn, &tls.Config{
		ServerName: target.host,
		RootCAs:    roots,
		MinVersion: tls.VersionTLS12,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			certificate, err := tls.LoadX509KeyPair(d.certificate, d.key)
			if err != nil {
				return nil, fmt.Errorf("reading the client certificate: %w", err)
			}
			return &certificate, nil
		},
	})
	handshake, cancel := context.WithTimeout(ctx, busHandshakeTimeout)
	defer cancel()
	if err := secured.HandshakeContext(handshake); err != nil {
		conn.Close()
		return nil, fmt.Errorf("the TLS handshake with %s: %w", target.hostPort, err)
	}
	return secured, nil
}

// trustFileRoots reads the CA file at each connection. A pod has no file
// when the broker's status names no trust bundle, and then the client
// checks the broker against the CAs of its image.
func trustFileRoots(path string) func(context.Context) (*x509.CertPool, error) {
	return func(context.Context) (*x509.CertPool, error) {
		encoded, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return certificatePool(encoded, path)
	}
}

// certificatePool parses PEM certificates, and refuses text with none.
func certificatePool(encoded []byte, source string) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(encoded) {
		return nil, fmt.Errorf("%s has no PEM certificate", source)
	}
	return pool, nil
}
