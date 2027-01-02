package main

// A client's connection to a Broker of mqtt-operator (its plan 03). The
// operator names the broker as a URL: mqtts:// for a broker with TLS, and
// mqtt:// for a broker in plaintext. Over mqtts://, the client checks the
// broker's certificate against the broker's CA and presents a certificate
// of its own, which the kubelet requests from the signer
// mqtt.liken.sh/client and writes into the pod's projected volume.
//
// The kubelet renews the certificate and the CA can rotate while a client
// runs, so the client reads its key and certificate again at each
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
	"path/filepath"
	"time"
)

// The paths of a client's key and certificate, and of the broker's CA, in
// each pod that connects over mqtts://. The mqtt-client crate, which the
// media browser connects with, reads the same paths.
//
// The podCertificate projection writes the key and the certificate chain
// into one file, at its credentialBundlePath: a PRIVATE KEY block, then
// the CERTIFICATE blocks of the chain. The kubelet makes a new key for
// each renewal and swaps the whole volume at once. A client that read the
// key and the certificate from two files could read one from before a
// swap and the other from after it, and present a pair that does not
// match. One read of the bundle returns a key and the certificate that
// was issued for it.
const (
	brokerCertificateDir  = "/var/run/mqtt/certificate"
	brokerTrustDir        = "/var/run/mqtt/trust"
	brokerCredentialsFile = "credentialbundle.pem"
	brokerCredentials     = brokerCertificateDir + "/" + brokerCredentialsFile
	brokerTrustFile       = "ca.crt"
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

// busConnectTimeout bounds the TCP connect, apart from the TLS
// handshake. A broker pod that is alive answers a SYN within
// milliseconds. A SYN to an address where nothing answers, such as a
// node that lost power, or a broker pod that was replaced while
// kube-proxy still sends its Service's traffic to the old pod, gets no
// answer, and the kernel retries it for about two minutes before the
// connect fails. Linux sends the SYN again 1 and 3 seconds after the
// first one, so in 5 seconds the client sends three SYNs, and a link
// that loses two of them still connects. After the limit, the client
// waits its backoff and dials again. The new dial has a new source
// port, so kube-proxy picks its endpoint from the Service's current
// endpoints.
const busConnectTimeout = 5 * time.Second

// brokerDialer opens one connection to a broker, with TLS when its URL is
// mqtts://.
type brokerDialer struct {
	address string
	// The credential bundle of the client's key and certificate.
	credentials string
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
	return brokerDialer{address: address, credentials: brokerCredentials, roots: trustDirRoots(brokerTrustDir)}
}

func (d brokerDialer) dial(ctx context.Context) (net.Conn, error) {
	target, err := parseBrokerURL(d.address)
	if err != nil {
		return nil, err
	}
	network := d.network
	if network == nil {
		network = func(ctx context.Context, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", address)
		}
	}
	connect, cancel := context.WithTimeout(ctx, busConnectTimeout)
	conn, err := network(connect, target.hostPort)
	cancel()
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
			return readCredentials(d.credentials)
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

// readCredentials reads the key and the certificate chain from one
// credential bundle. tls.X509KeyPair takes the certificates from the
// blocks of its first argument and the key from its second, and skips
// the other blocks, so it reads the one bundle twice. It also refuses a
// key that does not belong to the certificate.
func readCredentials(path string) (*tls.Certificate, error) {
	bundle, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the client certificate: %w", err)
	}
	certificate, err := tls.X509KeyPair(bundle, bundle)
	if err != nil {
		return nil, fmt.Errorf("reading the client certificate %s: %w", path, err)
	}
	return &certificate, nil
}

// trustDirRoots reads the CA file in the trust volume at each connection.
// A pod has no trust volume when the broker's status names no trust
// bundle, and then the client checks the broker against the CAs of its
// image. The choice depends on the volume's directory, and not on the
// file. A pod with a trust volume never trusts the CAs of its image: a
// read that finds no file in the volume is an error, and the client dials
// again after its wait.
func trustDirRoots(dir string) func(context.Context) (*x509.CertPool, error) {
	return func(context.Context) (*x509.CertPool, error) {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		path := filepath.Join(dir, brokerTrustFile)
		encoded, err := os.ReadFile(path)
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
