package main

// These tests run the client against a fake broker that speaks real TLS
// on a net.Pipe, with certificates that the test signs. The client reads
// its certificate, its key, and the CA from files, as it does in a pod.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// busAuthority is a CA that signs the broker's and the client's
// certificates.
type busAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

var testSerial int64

func newBusAuthority(t *testing.T) *busAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("making the CA's key: %v", err)
	}
	testSerial++
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(testSerial),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("signing the CA: %v", err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &busAuthority{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue signs a leaf for a server name or a client's common name, and
// returns it with its key in PEM.
func (a *busAuthority) issue(t *testing.T, name string, server bool) (certificate, key []byte) {
	t.Helper()
	leafKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("making a key: %v", err)
	}
	testSerial++
	template := &x509.Certificate{
		SerialNumber: big.NewInt(testSerial),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if server {
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		template.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, &leafKey.PublicKey, a.key)
	if err != nil {
		t.Fatalf("signing %s: %v", name, err)
	}
	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatalf("encoding the key: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

// clientFiles are the files that the kubelet writes into a client pod.
type clientFiles struct {
	bundle, trust string
}

func newClientFiles(t *testing.T) clientFiles {
	directory := t.TempDir()
	return clientFiles{
		bundle: filepath.Join(directory, "credentialbundle.pem"),
		trust:  filepath.Join(directory, "ca.crt"),
	}
}

// writeClient writes a new credential bundle with a certificate signed
// by authority, as the kubelet does when it renews one.
func (f clientFiles) writeClient(t *testing.T, authority *busAuthority, name string) {
	t.Helper()
	mustWrite(t, f.bundle, credentialBundle(t, authority, name))
}

// credentialBundle is the file that a podCertificate projection's
// credentialBundlePath names: the key as a PKCS #8 PRIVATE KEY block,
// and then the certificate chain.
func credentialBundle(t *testing.T, authority *busAuthority, name string) []byte {
	t.Helper()
	certificate, key := authority.issue(t, name, false)
	block, _ := pem.Decode(key)
	parsed, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("reading the key: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(parsed)
	if err != nil {
		t.Fatalf("encoding the key: %v", err)
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), certificate...)
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// tlsBroker is a fake broker behind TLS. Each connection that the
// client dials gets a new fakeBroker, and its TLS state and the
// ClientHello arrive on the channels after the handshake.
type tlsBroker struct {
	config  *tls.Config
	hellos  chan *tls.ClientHelloInfo
	states  chan tls.ConnectionState
	brokers chan *fakeBroker
}

// newTLSBroker serves the name with a certificate from authority, and
// asks each client for a certificate from clients.
func newTLSBroker(t *testing.T, authority *busAuthority, name string, clients *busAuthority) *tlsBroker {
	t.Helper()
	certificate, key := authority.issue(t, name, true)
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil {
		t.Fatalf("loading the broker's certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(clients.cert)
	broker := &tlsBroker{
		hellos:  make(chan *tls.ClientHelloInfo, 8),
		states:  make(chan tls.ConnectionState, 8),
		brokers: make(chan *fakeBroker, 8),
	}
	broker.config = &tls.Config{
		Certificates: []tls.Certificate{pair},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS12,
	}
	broker.config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		broker.hellos <- hello
		return nil, nil
	}
	return broker
}

// accept serves one connection: the handshake, then the MQTT session.
func (b *tlsBroker) accept(conn net.Conn) {
	secured := tls.Server(conn, b.config)
	if err := secured.Handshake(); err != nil {
		conn.Close()
		return
	}
	b.states <- secured.ConnectionState()
	b.brokers <- newFakeBroker(secured)
}

// startTLSBus starts a client of target whose network gives each dial
// one end of a pipe, with broker on the other end. It returns the
// client, the addresses that it dialed, and its connects.
func startTLSBus(t *testing.T, target *busTarget, broker *tlsBroker) (*Bus, <-chan string, <-chan *Bus) {
	t.Helper()
	dialed := make(chan string, 8)
	connected := make(chan *Bus, 8)
	bus := newBus(target, "media-operator", nil, func(b *Bus) { connected <- b }, nil)
	bus.network = func(ctx context.Context, address string) (net.Conn, error) {
		dialed <- address
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		go broker.accept(far)
		return newBufferedConn(t, near), nil
	}
	runBus(t, bus)
	return bus, dialed, connected
}

// bufferedConn returns from each Write at once and delivers the bytes
// from a goroutine, as a TCP send buffer does. A bare net.Pipe blocks
// each Write until the peer reads it. A TLS 1.3 broker that refuses the
// client's certificate writes its alert while the client writes its
// CONNECT, and over a bare pipe both writes would wait forever.
type bufferedConn struct {
	net.Conn
	writes chan []byte
	closed chan struct{}
	once   sync.Once
}

func newBufferedConn(t *testing.T, conn net.Conn) *bufferedConn {
	buffered := &bufferedConn{Conn: conn, writes: make(chan []byte, 64), closed: make(chan struct{})}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		for {
			select {
			case data := <-buffered.writes:
				if _, err := conn.Write(data); err != nil {
					return
				}
			case <-buffered.closed:
				return
			}
		}
	}()
	t.Cleanup(func() {
		buffered.Close()
		<-sent
	})
	return buffered
}

func (c *bufferedConn) Write(data []byte) (int, error) {
	select {
	case c.writes <- append([]byte(nil), data...):
		return len(data), nil
	case <-c.closed:
		return 0, net.ErrClosed
	}
}

func (c *bufferedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// runBus runs the client until the test ends.
func runBus(t *testing.T, bus *Bus) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-ended
	})
	go func() {
		defer close(ended)
		bus.Run(ctx)
	}()
}

// filesTarget parses address with the readers of files.
func filesTarget(t *testing.T, address string, files clientFiles) *busTarget {
	t.Helper()
	target, err := parseBusAddressWith(address, fileBundle(files.bundle), fileRoots(files.trust))
	if err != nil {
		t.Fatalf("parsing %s: %v", address, err)
	}
	return target
}

func receive[T any](t *testing.T, values <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(busTestTimeout):
		t.Fatalf("no %s arrived", what)
		var zero T
		return zero
	}
}

// The client connects with TLS 1.3 and the hybrid key exchange
// X25519MLKEM768, which Go's crypto/tls offers first, and presents its
// certificate from the files.
func TestTheClientConnectsWithTLSAndOffersTheHybridGroupFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "system:serviceaccount:den:media-client")
		broker := newTLSBroker(t, authority, "bus.liken-system.svc", authority)

		_, dialed, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.liken-system.svc:8883", files), broker)

		mustMatch(t, receive(t, dialed, "dial"), "bus.liken-system.svc:8883")
		hello := receive(t, broker.hellos, "ClientHello")
		mustMatch(t, hello.SupportedCurves[0], tls.X25519MLKEM768)
		state := receive(t, broker.states, "handshake")
		mustMatch(t, state.Version, uint16(tls.VersionTLS13))
		mustMatch(t, state.CurveID, tls.X25519MLKEM768)
		mustMatch(t, state.PeerCertificates[0].Subject.CommonName, "system:serviceaccount:den:media-client")
		receive(t, connected, "CONNACK")
	})
}

// An mqtts:// URL with no port dials the port that IANA registered for
// MQTT over TLS.
func TestAnMQTTSAddressWithNoPortDials8883(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "client")
		broker := newTLSBroker(t, authority, "bus.example", authority)

		_, dialed, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.example", files), broker)

		mustMatch(t, receive(t, dialed, "dial"), "bus.example:8883")
		receive(t, connected, "CONNACK")
	})
}

// An external broker can have an older TLS, so the client accepts 1.2.
func TestTheClientAcceptsABrokerOfTLS12(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "client")
		broker := newTLSBroker(t, authority, "bus.example", authority)
		broker.config.MaxVersion = tls.VersionTLS12

		startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)

		mustMatch(t, receive(t, broker.states, "handshake").Version, uint16(tls.VersionTLS12))
	})
}

// The client checks the broker's certificate against the host of the
// URL, so a broker with a certificate for another name is refused.
func TestTheClientRefusesABrokerWhoseCertificateNamesAnotherHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "client")
		broker := newTLSBroker(t, authority, "other.example", authority)

		bus, _, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)
		synctest.Wait()

		mustMatch(t, len(connected), 0)
		mustMatch(t, bus.Connected(), false)
	})
}

// The client reads its certificate at each handshake, so the
// connection after the kubelet renewed it presents the new one.
func TestTheClientPresentsARenewedCertificateOnItsNextConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "first")
		broker := newTLSBroker(t, authority, "bus.example", authority)
		_, _, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)
		mustMatch(t, receive(t, broker.states, "first handshake").PeerCertificates[0].Subject.CommonName, "first")
		receive(t, connected, "first CONNACK")

		files.writeClient(t, authority, "renewed")
		receive(t, broker.brokers, "first session").conn.Close()

		mustMatch(t, receive(t, broker.states, "second handshake").PeerCertificates[0].Subject.CommonName, "renewed")
	})
}

// The client reads the CA file at each connection, so a broker whose
// certificate comes from a rotated CA is trusted once the kubelet wrote
// the new bundle.
func TestTheClientReadsTheCAAgainAtEachConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old, rotated, files := newBusAuthority(t), newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, old.pem)
		files.writeClient(t, old, "client")
		broker := newTLSBroker(t, rotated, "bus.example", old)
		_, _, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)
		synctest.Wait()
		mustMatch(t, len(connected), 0)

		mustWrite(t, files.trust, append(append([]byte{}, old.pem...), rotated.pem...))
		time.Sleep(busMaxBackoff)

		receive(t, connected, "CONNACK after the rotation")
	})
}

// A broker that asks for a certificate gets none when the files are
// missing, and the client does not connect.
func TestTheClientDoesNotConnectWithoutItsCertificate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		authority, files := newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		broker := newTLSBroker(t, authority, "bus.example", authority)

		_, _, connected := startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)
		synctest.Wait()

		mustMatch(t, len(connected), 0)
	})
}

// An mqtt:// address connects with no TLS.
func TestAnMQTTAddressConnectsInPlaintext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target, err := parseBusAddress("mqtt://bus.example")
		mustSucceed(t, err)
		bus := newBus(target, "media-operator", nil, nil, nil)
		dialed := make(chan string, 1)
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close(); far.Close() })
		bus.network = func(ctx context.Context, address string) (net.Conn, error) {
			dialed <- address
			return near, nil
		}
		broker := newFakeBroker(far)
		bus.Subscribe("liken/media/plays/+/+/status")
		runBus(t, bus)

		mustMatch(t, receive(t, dialed, "dial"), "bus.example:1883")
		mustMatch(t, receive(t, broker.subs, "SUBSCRIBE"), "liken/media/plays/+/+/status")
	})
}

// Retarget closes the open connection and dials the new broker at once,
// with no backoff.
func TestRetargetDialsTheNewBrokerAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dialed := make(chan string, 4)
		brokers := make(chan *fakeBroker, 4)
		connected := make(chan *Bus, 4)
		first, err := parseBusAddress("mqtt://first.example")
		mustSucceed(t, err)
		bus := newBus(first, "media-operator", nil, func(b *Bus) { connected <- b }, nil)
		bus.network = func(ctx context.Context, address string) (net.Conn, error) {
			dialed <- address
			near, far := net.Pipe()
			t.Cleanup(func() { near.Close(); far.Close() })
			brokers <- newFakeBroker(far)
			return near, nil
		}
		runBus(t, bus)
		mustMatch(t, receive(t, dialed, "first dial"), "first.example:1883")
		receive(t, connected, "first CONNACK")
		old := receive(t, brokers, "first broker")

		second, err := parseBusAddress("mqtt://second.example:1884")
		mustSucceed(t, err)
		began := time.Now()
		bus.Retarget(second)

		mustMatch(t, receive(t, dialed, "second dial"), "second.example:1884")
		mustMatch(t, time.Since(began), time.Duration(0))
		receive(t, connected, "second CONNACK")
		_, err = old.conn.Read(make([]byte, 1))
		mustMatch(t, errors.Is(err, net.ErrClosed) || err != nil, true)
	})
}

// A client with no target dials nothing until Retarget names one, and
// Retarget to nil closes the connection and dials nothing.
func TestAClientWithNoTargetDialsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dials := make(chan string, 4)
		bus := newBus(nil, "media-operator", nil, nil, nil)
		bus.network = func(ctx context.Context, address string) (net.Conn, error) {
			dials <- address
			near, far := net.Pipe()
			t.Cleanup(func() { near.Close(); far.Close() })
			newFakeBroker(far)
			return near, nil
		}
		runBus(t, bus)
		time.Sleep(time.Hour)
		mustMatch(t, len(dials), 0)

		target, err := parseBusAddress("mqtt://bus.example")
		mustSucceed(t, err)
		bus.Retarget(target)
		receive(t, dials, "dial")
		synctest.Wait()
		mustMatch(t, bus.Connected(), true)

		bus.Retarget(nil)
		synctest.Wait()
		time.Sleep(time.Hour)

		mustMatch(t, bus.Connected(), false)
		mustMatch(t, len(dials), 0)
	})
}

func TestParseBusAddress(t *testing.T) {
	cases := []struct {
		name    string
		address string
		dial    string
		secured bool
	}{
		{"an mqtts URL with a port", "mqtts://bus.liken-system.svc:8883", "bus.liken-system.svc:8883", true},
		{"an mqtts URL with no port", "mqtts://bus.example", "bus.example:8883", true},
		{"an mqtt URL with no port", "mqtt://bus.example", "bus.example:1883", false},
		{"an IPv6 host", "mqtt://[fd00::1]:1884", "[fd00::1]:1884", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target, err := parseBusAddress(c.address)
			mustSucceed(t, err)
			mustMatch(t, target.dial, c.dial)
			mustMatch(t, target.tls != nil, c.secured)
			mustMatch(t, target.address, c.address)
		})
	}
}

func TestParseBusAddressRefusesAValueThatIsNotABusURL(t *testing.T) {
	for _, address := range []string{
		"bus.liken-system.svc:1883",
		"ws://bus.example",
		"mqtts://",
		"mqtt://user:secret@bus.example",
		"mqtt://bus.example/topic",
		"mqtt://bus.example?x=1",
		"mqtt://bus.example#x",
		"mqtt://bus example",
	} {
		t.Run(address, func(t *testing.T) {
			_, err := parseBusAddress(address)
			mustMatch(t, errors.Is(err, errBusAddress), true)
		})
	}
}

// A pod has no trust volume when its Broker is external and names no CA,
// and it checks the broker against the CAs of its image, which a nil
// pool means to crypto/tls.
func TestNoTrustVolumeMeansTheCAsOfTheImage(t *testing.T) {
	pool, err := fileRoots(filepath.Join(t.TempDir(), "trust", "ca.crt"))()
	mustSucceed(t, err)
	mustMatch(t, pool == nil, true)
}

// A pod with a trust volume trusts only the CA in it. A read that finds
// no file there fails, and the client dials again after its wait, so it
// never falls back to the CAs of its image.
func TestAMissingCAFileInTheTrustVolumeIsAnError(t *testing.T) {
	_, err := fileRoots(filepath.Join(t.TempDir(), "ca.crt"))()
	mustFail(t, err)
}

func TestACAFileWithNoCertificateIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.crt")
	mustWrite(t, path, []byte("not a certificate"))
	_, err := fileRoots(path)()
	mustFail(t, err)
}

// The kubelet writes a projected volume as a directory of files behind
// the symbolic link ..data, and it renews the files by pointing ..data at
// a new directory. A credential bundle has the key and the certificate
// in one file, so one read returns a pair from one side of the swap.
func TestTheClientReadsTheBundleThatTheKubeletSwappedIn(t *testing.T) {
	authority, volume := newBusAuthority(t), t.TempDir()
	write := func(directory string, name string) {
		mustSucceed(t, os.Mkdir(filepath.Join(volume, directory), 0o755))
		mustWrite(t, filepath.Join(volume, directory, "credentialbundle.pem"), credentialBundle(t, authority, name))
		mustSucceed(t, os.Symlink(directory, filepath.Join(volume, "..data_tmp")))
		mustSucceed(t, os.Rename(filepath.Join(volume, "..data_tmp"), filepath.Join(volume, "..data")))
	}
	write("..first", "first")
	mustSucceed(t, os.Symlink("..data/credentialbundle.pem", filepath.Join(volume, "credentialbundle.pem")))
	read := fileBundle(filepath.Join(volume, "credentialbundle.pem"))
	first, err := read()
	mustSucceed(t, err)

	write("..renewed", "renewed")
	mustSucceed(t, os.RemoveAll(filepath.Join(volume, "..first")))
	renewed, err := read()
	mustSucceed(t, err)

	mustMatch(t, first.Leaf.Subject.CommonName, "first")
	mustMatch(t, renewed.Leaf.Subject.CommonName, "renewed")
}

// A bundle with a certificate and no key, or a key and no certificate,
// presents nothing, and the broker that asked for a certificate refuses
// the connection.
func TestABundleWithoutTheKeyOrTheCertificateIsRefused(t *testing.T) {
	authority := newBusAuthority(t)
	certificate, key := authority.issue(t, "client", false)
	for _, each := range []struct {
		name     string
		contents []byte
	}{
		{"only the certificate", certificate},
		{"only the key", key},
		{"an empty file", nil},
	} {
		t.Run(each.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentialbundle.pem")
			mustWrite(t, path, each.contents)
			_, err := fileBundle(path)()
			mustFail(t, err)
		})
	}
}
