package main

// The tests of a client's connection to a broker run real TLS on
// net.Pipe, with a CA and certificates that each test mints.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// brokerAuthority is one CA that signs the broker's certificate and the
// clients' certificates, as the signer mqtt.liken.sh/client does.
type brokerAuthority struct {
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
	pem         []byte
	serial      int64
}

func newBrokerAuthority(t *testing.T) *brokerAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("minting the CA's key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mqtt.liken.sh client CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("minting the CA: %v", err)
	}
	certificate, _ := x509.ParseCertificate(der)
	return &brokerAuthority{certificate: certificate, key: key, serial: 1,
		pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue signs a leaf with the common name, for the DNS names given, and
// answers it as a tls.Certificate and as its PEM files.
func (a *brokerAuthority) issue(t *testing.T, commonName string, names ...string) (tls.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("minting a key: %v", err)
	}
	a.serial++
	template := &x509.Certificate{
		SerialNumber: big.NewInt(a.serial),
		Subject:      pkix.Name{CommonName: commonName},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.certificate, &key.PublicKey, a.key)
	if err != nil {
		t.Fatalf("signing a certificate: %v", err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certificatePEM, keyPEM)
	if err != nil {
		t.Fatalf("pairing a certificate: %v", err)
	}
	return pair, certificatePEM, keyPEM
}

// clientFiles writes a client's credential bundle and the broker's CA
// where a pod's projected volumes would put them, under a directory of
// the test.
type clientFiles struct {
	credentials, trustDir, trust string
}

func writeClientFiles(t *testing.T, authority *brokerAuthority, commonName string) clientFiles {
	t.Helper()
	dir := t.TempDir()
	trustDir := filepath.Join(dir, "trust")
	if err := os.Mkdir(trustDir, 0o700); err != nil {
		t.Fatalf("making the trust volume: %v", err)
	}
	files := clientFiles{credentials: filepath.Join(dir, "credentialbundle.pem"), trustDir: trustDir,
		trust: filepath.Join(trustDir, "ca.crt")}
	files.renew(t, authority, commonName)
	if err := os.WriteFile(files.trust, authority.pem, 0o600); err != nil {
		t.Fatalf("writing the CA: %v", err)
	}
	return files
}

// renew writes a new key and certificate into the bundle.
func (f clientFiles) renew(t *testing.T, authority *brokerAuthority, commonName string) {
	t.Helper()
	if err := os.WriteFile(f.credentials, authority.bundle(t, commonName), 0o600); err != nil {
		t.Fatalf("writing the credential bundle: %v", err)
	}
}

// bundle issues a certificate and answers the credential bundle that the
// kubelet writes for it: the key, then the chain.
func (a *brokerAuthority) bundle(t *testing.T, commonName string) []byte {
	t.Helper()
	_, certificate, key := a.issue(t, commonName)
	return append(key, certificate...)
}

func (f clientFiles) dialer(address string, network func(context.Context, string) (net.Conn, error)) brokerDialer {
	return brokerDialer{address: address, credentials: f.credentials, roots: trustDirRoots(f.trustDir), network: network}
}

// tlsBroker accepts TLS on the far end of each pipe that a client dials,
// requires a client certificate from its CA, and records what each
// handshake showed.
type tlsBroker struct {
	config    *tls.Config
	addresses chan string
	hellos    chan *tls.ClientHelloInfo
	clients   chan string
	failures  chan error
}

func newTLSBroker(t *testing.T, authority *brokerAuthority, name string) *tlsBroker {
	t.Helper()
	certificate, _, _ := authority.issue(t, name, name)
	clientCAs := x509.NewCertPool()
	clientCAs.AddCert(authority.certificate)
	broker := &tlsBroker{addresses: make(chan string, 8), hellos: make(chan *tls.ClientHelloInfo, 8),
		clients: make(chan string, 8), failures: make(chan error, 8)}
	broker.config = &tls.Config{
		Certificates: []tls.Certificate{certificate},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    clientCAs,
		// A session ticket is a write after the handshake that no client
		// of the tests reads.
		SessionTicketsDisabled: true,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			broker.hellos <- hello
			return nil, nil
		},
	}
	return broker
}

// network is the dialer's network: each dial is a pipe, and the broker
// serves the far end.
func (b *tlsBroker) network(_ context.Context, address string) (net.Conn, error) {
	b.addresses <- address
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		server := tls.Server(far, b.config)
		if err := server.Handshake(); err != nil {
			b.failures <- err
			return
		}
		b.clients <- server.ConnectionState().PeerCertificates[0].SerialNumber.String()
		// The broker reads until the client closes. A pipe has no buffer,
		// so a write that the client never reads, or a close_notify that
		// the broker never reads, would hold the close until the TLS
		// close deadline of 5 seconds on the wall clock.
		_, _ = io.Copy(io.Discard, server)
	}()
	return near, nil
}

// A client of an mqtts:// broker offers the hybrid post-quantum key
// exchange first, checks the broker's name, and presents its own
// certificate.
func TestAClientOffersX25519MLKEM768FirstAndPresentsItsCertificate(t *testing.T) {
	authority := newBrokerAuthority(t)
	broker := newTLSBroker(t, authority, "bus.liken-system.svc")
	files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")

	conn, err := files.dialer("mqtts://bus.liken-system.svc", broker.network).dial(t.Context())
	if err != nil {
		t.Fatalf("dialing the broker: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	if got := <-broker.addresses; got != "bus.liken-system.svc:8883" {
		t.Errorf("the client dialed %q, want port 8883 of the URL's host", got)
	}
	hello := <-broker.hellos
	if len(hello.SupportedCurves) == 0 || hello.SupportedCurves[0] != tls.X25519MLKEM768 {
		t.Errorf("the client offers the groups %v first, want X25519MLKEM768", hello.SupportedCurves)
	}
	if hello.ServerName != "bus.liken-system.svc" {
		t.Errorf("the client sent the server name %q, want the URL's host", hello.ServerName)
	}
	if got := <-broker.clients; got == "" {
		t.Error("the broker read no client certificate")
	}
}

// The kubelet renews a pod's certificate while its client runs, and the
// next connection presents the new one.
func TestAClientPresentsARenewedCertificateAtItsNextConnection(t *testing.T) {
	authority := newBrokerAuthority(t)
	broker := newTLSBroker(t, authority, "bus.liken-system.svc")
	files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")
	dialer := files.dialer("mqtts://bus.liken-system.svc:8883", broker.network)

	first, err := dialer.dial(t.Context())
	if err != nil {
		t.Fatalf("dialing the broker: %v", err)
	}
	first.Close()
	before := <-broker.clients
	files.renew(t, authority, "system:serviceaccount:house:library-client")
	second, err := dialer.dial(t.Context())
	if err != nil {
		t.Fatalf("dialing the broker again: %v", err)
	}
	second.Close()

	if after := <-broker.clients; after == before {
		t.Errorf("the second connection presented serial %s again, want the renewed certificate", after)
	}
}

// The CA rotates while a client runs, and the next connection trusts the
// CA that the file has then.
func TestAClientReadsTheBrokersCAAtEachConnection(t *testing.T) {
	old, rotated := newBrokerAuthority(t), newBrokerAuthority(t)
	files := writeClientFiles(t, rotated, "system:serviceaccount:house:library-client")
	if err := os.WriteFile(files.trust, old.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	broker := newTLSBroker(t, rotated, "bus.liken-system.svc")
	dialer := files.dialer("mqtts://bus.liken-system.svc", broker.network)

	if _, err := dialer.dial(t.Context()); err == nil {
		t.Fatal("the client trusted a broker that the CA in its file did not sign")
	}
	if err := os.WriteFile(files.trust, rotated.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	conn, err := dialer.dial(t.Context())
	if err != nil {
		t.Fatalf("after the CA file changed, dialing the broker: %v", err)
	}
	conn.Close()
}

// A broker whose certificate names another host is refused.
func TestAClientRefusesABrokerWhoseCertificateNamesAnotherHost(t *testing.T) {
	authority := newBrokerAuthority(t)
	broker := newTLSBroker(t, authority, "elsewhere.liken-system.svc")
	files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")

	_, err := files.dialer("mqtts://bus.liken-system.svc", broker.network).dial(t.Context())

	if err == nil || !strings.Contains(err.Error(), "bus.liken-system.svc") {
		t.Errorf("err = %v, want the handshake refused for the name", err)
	}
}

// An mqtt:// address is a plaintext connection, with no handshake.
func TestAClientOfAnMQTTAddressConnectsInPlaintext(t *testing.T) {
	dialed := make(chan string, 1)
	near, far := net.Pipe()
	t.Cleanup(func() { near.Close(); far.Close() })
	dialer := brokerDialer{address: "mqtt://bus.liken-system.svc", network: func(_ context.Context, address string) (net.Conn, error) {
		dialed <- address
		return near, nil
	}}

	conn, err := dialer.dial(t.Context())

	if err != nil || conn != near {
		t.Fatalf("dial = %v, %v, want the pipe itself", conn, err)
	}
	if got := <-dialed; got != "bus.liken-system.svc:1883" {
		t.Errorf("the client dialed %q, want port 1883", got)
	}
}

// A value that is not an mqtt:// or mqtts:// URL is refused before any
// dial, and the error says which forms the client takes.
func TestAClientRefusesAnAddressThatIsNotABrokerURL(t *testing.T) {
	cases := []struct{ name, address, want string }{
		{"a bare host and port", "bus.liken-system.svc:1883", "mqtt:// or mqtts://"},
		{"another scheme", "https://bus.liken-system.svc", "mqtt:// or mqtts://"},
		{"no host", "mqtts://:8883", "no host"},
		{"no URL", "mqtt://bus\x7f", "not a URL"},
		{"a path", "mqtts://bus.liken-system.svc/topics", "path, query, or fragment"},
		{"a query", "mqtts://bus.liken-system.svc?insecure=true", "path, query, or fragment"},
		{"a fragment", "mqtts://bus.liken-system.svc#bus", "path, query, or fragment"},
		{"a user", "mqtts://library@bus.liken-system.svc", "user, path, query, or fragment"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			dialer := brokerDialer{address: one.address, network: func(context.Context, string) (net.Conn, error) {
				t.Error("the client dialed an address it should refuse")
				return nil, nil
			}}

			_, err := dialer.dial(t.Context())

			if err == nil || !strings.Contains(err.Error(), one.want) {
				t.Errorf("err = %v, want it to say %q", err, one.want)
			}
		})
	}
}

// A pod with no trust volume trusts the CAs of its image. A pod with a
// trust volume trusts only the CA in it, so a volume with no ca.crt, or a
// ca.crt with no certificate, is an error that names the file.
func TestTheTrustVolumeOfAPod(t *testing.T) {
	missing, err := trustDirRoots(filepath.Join(t.TempDir(), "trust"))(t.Context())
	if missing != nil || err != nil {
		t.Errorf("roots = %v, %v with no trust volume, want none, which is the image's CAs", missing, err)
	}
	empty := t.TempDir()
	if _, err := trustDirRoots(empty)(t.Context()); err == nil || !strings.Contains(err.Error(), "ca.crt") {
		t.Errorf("err = %v with a trust volume and no ca.crt, want an error that names ca.crt", err)
	}
	unreadable := t.TempDir()
	if err := os.WriteFile(filepath.Join(unreadable, "ca.crt"), []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := trustDirRoots(unreadable)(t.Context()); err == nil || !strings.Contains(err.Error(), unreadable) {
		t.Errorf("err = %v, want it to name the file in %s", err, unreadable)
	}
}

// A client whose credential bundle is missing ends the handshake with an
// error that says so.
func TestAClientWithNoCertificateFileSaysSo(t *testing.T) {
	authority := newBrokerAuthority(t)
	broker := newTLSBroker(t, authority, "bus.liken-system.svc")
	files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")
	os.Remove(files.credentials)

	_, err := files.dialer("mqtts://bus.liken-system.svc", broker.network).dial(t.Context())

	if err == nil || !strings.Contains(err.Error(), "client certificate") {
		t.Errorf("err = %v, want it to name the client certificate", err)
	}
}

// A pod reads its key and certificate from the credential bundle at the
// path that the media-screen crate reads too.
func TestAPodsDialerReadsTheFixedPaths(t *testing.T) {
	dialer := podBrokerDialer("mqtts://bus.liken-system.svc")
	if dialer.credentials != "/var/run/mqtt/certificate/credentialbundle.pem" {
		t.Errorf("the pod reads %s, want the fixed path of the credential bundle", dialer.credentials)
	}
}

// kubeletVolume writes files the way the kubelet's atomic writer does:
// each version in a directory of its own, a symlink ..data to the
// current version, and a symlink for each file to its name under
// ..data. The kubelet renames a new ..data over the old one, so one
// open of a file sees one version. The volume removes each version two
// versions after it was current, so a read that resolved ..data just
// before a swap still finds its file.
type kubeletVolume struct {
	dir     string
	version int
}

func newKubeletVolume(t *testing.T, name string, contents []byte) *kubeletVolume {
	t.Helper()
	volume := &kubeletVolume{dir: t.TempDir()}
	volume.write(t, name, contents)
	if err := os.Symlink(filepath.Join("..data", name), filepath.Join(volume.dir, name)); err != nil {
		t.Fatalf("linking %s: %v", name, err)
	}
	return volume
}

// write puts a new version of the file in place with one rename.
func (v *kubeletVolume) write(t *testing.T, name string, contents []byte) {
	t.Helper()
	v.version++
	version := fmt.Sprintf("..version-%d", v.version)
	if err := os.Mkdir(filepath.Join(v.dir, version), 0o700); err != nil {
		t.Errorf("making a version: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(v.dir, version, name), contents, 0o600); err != nil {
		t.Errorf("writing a version: %v", err)
		return
	}
	next := filepath.Join(v.dir, "..data_tmp")
	if err := os.Symlink(version, next); err != nil {
		t.Errorf("linking a version: %v", err)
		return
	}
	if err := os.Rename(next, filepath.Join(v.dir, "..data")); err != nil {
		t.Errorf("swapping in a version: %v", err)
	}
	os.RemoveAll(filepath.Join(v.dir, fmt.Sprintf("..version-%d", v.version-2)))
}

// The kubelet renews the certificate with a new key while the client
// dials. Each handshake presents a key and the certificate that was
// issued for it, so the broker accepts every one.
func TestAClientReadsAMatchingKeyAndCertificateWhileTheKubeletRenewsThem(t *testing.T) {
	authority := newBrokerAuthority(t)
	broker := newTLSBroker(t, authority, "bus.liken-system.svc")
	files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")
	bundles := make([][]byte, 8)
	for index := range bundles {
		bundles[index] = authority.bundle(t, "system:serviceaccount:house:library-client")
	}
	volume := newKubeletVolume(t, "credentialbundle.pem", bundles[0])
	files.credentials = filepath.Join(volume.dir, "credentialbundle.pem")
	dialer := files.dialer("mqtts://bus.liken-system.svc", broker.network)
	stop, renewed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(renewed)
		for index := 1; ; index++ {
			select {
			case <-stop:
				return
			default:
				volume.write(t, "credentialbundle.pem", bundles[index%len(bundles)])
			}
		}
	}()

	// The broker's channels hold 8 handshakes, so the test dials fewer.
	for range 6 {
		conn, err := dialer.dial(t.Context())
		if err != nil {
			t.Errorf("dialing the broker while the kubelet renews the certificate: %v", err)
			continue
		}
		conn.Close()
		<-broker.clients
	}
	close(stop)
	<-renewed
}
