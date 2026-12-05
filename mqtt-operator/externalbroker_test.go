package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// fakeMQTT is a broker that answers CONNECT and PINGREQ.
type fakeMQTT struct {
	// tls, when set, makes the broker a TLS server.
	tls *tls.Config
	// username and password, when set, are the only credentials the
	// broker accepts.
	username, password string
	// connected receives each connection the broker accepted, so a
	// test can close it.
	connected chan net.Conn
	// silent makes the broker read each PINGREQ and answer none, as a
	// broker that hangs does.
	silent bool

	// sessions is the open connection of each client identifier. A
	// CONNECT with the identifier of an open connection closes that
	// connection, as Mosquitto does (MQTT 3.1.1 section 3.1.4).
	mu        sync.Mutex
	sessions  map[string]net.Conn
	takeovers int
}

// takeOver records the connection as the session of its identifier,
// and closes the connection that had it.
func (f *fakeMQTT) takeOver(id string, conn net.Conn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]net.Conn{}
	}
	if older, open := f.sessions[id]; open {
		f.takeovers++
		older.Close()
	}
	f.sessions[id] = conn
}

func (f *fakeMQTT) takeoverCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.takeovers
}

func (f *fakeMQTT) serve(conn net.Conn) {
	if f.tls != nil {
		unblocked := unblockedWrites(conn)
		secured := tls.Server(unblocked, f.tls)
		if err := secured.Handshake(); err != nil {
			unblocked.Close()
			return
		}
		conn = secured
	}
	reader := bufio.NewReader(conn)
	connect, err := readPacket(reader)
	if err != nil || connect.kind != packetConnect {
		conn.Close()
		return
	}
	code := byte(0)
	if f.username != "" && credentialsOf(connect.body) != f.username+":"+f.password {
		code = 4
	}
	if _, err := conn.Write([]byte{packetConnack << 4, 2, 0, code}); err != nil || code != 0 {
		conn.Close()
		return
	}
	f.takeOver(clientIDOf(connect.body), conn)
	if f.connected != nil {
		f.connected <- conn
	}
	for {
		p, err := readPacket(reader)
		if err != nil {
			conn.Close()
			return
		}
		if p.kind == packetPingreq && !f.silent {
			_, _ = conn.Write([]byte{packetPingresp << 4, 0})
		}
	}
}

// unblockedWrites makes each Write return at once and sends the bytes
// from a goroutine. A TLS server writes its whole first flight while a
// client that refuses the certificate stops reading and writes its
// alert. A net.Pipe has no buffer, so without this both ends would wait
// on each other until the deadline, which a TCP socket's buffer
// prevents.
func unblockedWrites(conn net.Conn) net.Conn {
	queued := make(chan []byte, 64)
	go func() {
		for chunk := range queued {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
		}
	}()
	return &queuedConn{Conn: conn, queued: queued}
}

type queuedConn struct {
	net.Conn
	queued chan []byte
	once   sync.Once
}

func (c *queuedConn) Close() error {
	c.once.Do(func() { close(c.queued) })
	return c.Conn.Close()
}

// Write drops the bytes when the queue is full, which happens only after
// the peer stopped reading.
func (c *queuedConn) Write(b []byte) (int, error) {
	select {
	case c.queued <- append([]byte(nil), b...):
	default:
	}
	return len(b), nil
}

// clientIDOf reads the client identifier from a CONNECT body.
func clientIDOf(body []byte) string {
	length := int(binary.BigEndian.Uint16(body[10:]))
	return string(body[12 : 12+length])
}

// credentialsOf reads username:password from a CONNECT body.
func credentialsOf(body []byte) string {
	flags := body[7]
	rest := body[10:]
	field := func() string {
		length := int(binary.BigEndian.Uint16(rest))
		value := string(rest[2 : 2+length])
		rest = rest[2+length:]
		return value
	}
	field() // the client identifier
	var parts []string
	if flags&0x80 != 0 {
		parts = append(parts, field())
	}
	if flags&0x40 != 0 {
		parts = append(parts, field())
	}
	return strings.Join(parts, ":")
}

// testCA is a CA and a server certificate it signed for broker.example.
type testCA struct {
	pem    string
	server tls.Certificate
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("making the CA's key: %v", err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("signing the CA: %v", err)
	}
	ca, _ := x509.ParseCertificate(der)
	serverKey, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2),
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"broker.example"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature},
		ca, serverKey.Public(), key)
	if err != nil {
		t.Fatalf("signing the server's certificate: %v", err)
	}
	return testCA{
		pem:    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		server: tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: serverKey},
	}
}

func (w *world) putCAConfigMap(ca testCA) {
	w.api.put(configMapsStore, corev1.ConfigMap{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: "broker-ca", Namespace: "media"}, Data: map[string]string{"ca.crt": ca.pem}})
}

func tlsBroker(name string) broker {
	b := externalBrokerAt(name, "mqtts://broker.example:8883")
	b.Spec.External.CertificateAuthority = &certificateAuthority{ConfigMapName: "broker-ca"}
	return b
}

func TestAnExternalBrokerReportsTheTLSItNegotiated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		ca := newTestCA(t)
		w.network.listen("broker.example:8883", (&fakeMQTT{tls: &tls.Config{Certificates: []tls.Certificate{ca.server}}}).serve)
		w.putCAConfigMap(ca)
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()

		b := w.broker(t, "media", "house")
		if c := conditionOf(t, b, conditionReachable); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Fatalf("Reachable is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
		if b.Status.TLS == nil || b.Status.TLS.Version != "1.3" || b.Status.TLS.KeyExchangeGroup != "X25519MLKEM768" {
			t.Errorf("status.tls is %+v, want TLS 1.3 with X25519MLKEM768", b.Status.TLS)
		}
		if b.Status.Address != "mqtts://broker.example:8883" {
			t.Errorf("status.address is %q, want the external address", b.Status.Address)
		}
	})
}

func TestAnExternalBrokerThatDropsTheConnectionIsUnreachableUntilItReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		connected := make(chan net.Conn, 4)
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected}).serve)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()
		first := <-connected
		// The broker goes away: the connection closes, and the port
		// refuses the next dial.
		w.network.listen("broker.example:1883", func(conn net.Conn) { conn.Close() })
		first.Close()
		synctest.Wait()

		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.False || c.Reason != reasonUnreachable {
			t.Errorf("Reachable is %s %s, want False %s after the connection closed", c.Status, c.Reason, reasonUnreachable)
		}
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected}).serve)
		time.Sleep(longestWait)
		synctest.Wait()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.True {
			t.Errorf("Reachable is %s %s, want True after the broker returned", c.Status, c.Reason)
		}
	})
}

func TestTheOperatorKeepsAnOpenConnectionAndDoesNotDialAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.network.listen("broker.example:1883", (&fakeMQTT{}).serve)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := w.network.dialCount("broker.example:1883"); got != 1 {
			t.Errorf("the operator dialed %d times in an hour, want 1", got)
		}
	})
}

func TestAnExternalBrokerReportsWhyItCannotConnect(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*world, *broker)
		reason string
	}{
		{"a port that refuses", func(*world, *broker) {}, reasonUnreachable},
		{"an address with no host", func(_ *world, b *broker) { b.Spec.External.Address = "mqtt://:1883" }, reasonInvalidAddress},
		{"a Secret that does not exist", func(_ *world, b *broker) {
			b.Spec.External.CredentialsSecretName = "missing"
		}, reasonCredentialsUnavailable},
		{"a Secret that is not labeled for the Broker", func(w *world, b *broker) {
			w.network.listen("broker.example:1883", (&fakeMQTT{username: "house", password: "right"}).serve)
			w.api.put(secretsStore, corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
				ObjectMeta: metav1.ObjectMeta{Name: "database", Namespace: "media", Labels: map[string]string{brokerLabel: "another"}},
				Data:       map[string][]byte{usernameKey: []byte("house"), passwordKey: []byte("right")}})
			b.Spec.External.CredentialsSecretName = "database"
		}, reasonCredentialsUnavailable},
		{"wrong credentials", func(w *world, b *broker) {
			w.network.listen("broker.example:1883", (&fakeMQTT{username: "house", password: "right"}).serve)
			w.api.put(secretsStore, corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
				ObjectMeta: metav1.ObjectMeta{Name: "login", Namespace: "media", Labels: map[string]string{brokerLabel: "house"}},
				Data:       map[string][]byte{usernameKey: []byte("house"), passwordKey: []byte("wrong")}})
			b.Spec.External.CredentialsSecretName = "login"
		}, reasonConnectionRefused},
		{"a CA that does not sign the broker's certificate", func(w *world, b *broker) {
			w.network.listen("broker.example:8883", (&fakeMQTT{tls: &tls.Config{Certificates: []tls.Certificate{newTestCA(t).server}}}).serve)
			w.putCAConfigMap(newTestCA(t))
			*b = tlsBroker("house")
		}, reasonTLSHandshakeRefused},
		{"a CA ConfigMap that does not exist", func(_ *world, b *broker) { *b = tlsBroker("house") }, reasonCertificateAuthorityUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				b := externalBrokerAt("house", "mqtt://broker.example:1883")
				c.setup(w, &b)
				w.putBroker(b)
				w.waitForIdle()
				got := conditionOf(t, w.broker(t, "media", "house"), conditionReachable)
				if got.Status != conditions.False || got.Reason != c.reason {
					t.Errorf("Reachable is %s %s %q, want False %s", got.Status, got.Reason, got.Message, c.reason)
				}
			})
		})
	}
}

func TestTheRightCredentialsConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.network.listen("broker.example:1883", (&fakeMQTT{username: "house", password: "right"}).serve)
		w.api.put(secretsStore, corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
			ObjectMeta: metav1.ObjectMeta{Name: "login", Namespace: "media", Labels: map[string]string{brokerLabel: "house"}},
			Data:       map[string][]byte{usernameKey: []byte("house"), passwordKey: []byte("right")}})
		b := externalBrokerAt("house", "mqtt://broker.example:1883")
		b.Spec.External.CredentialsSecretName = "login"
		w.putBroker(b)
		w.waitForIdle()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.True {
			t.Errorf("Reachable is %s %s %q, want True", c.Status, c.Reason, c.Message)
		}
	})
}

func TestADeletedExternalBrokerClosesItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		connected := make(chan net.Conn, 1)
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected}).serve)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()
		conn := <-connected
		w.api.remove(brokersStore, "media", "house")
		w.waitForIdle()
		if _, err := conn.Read(make([]byte, 1)); err == nil {
			t.Errorf("the connection is still open after the Broker was deleted")
		}
	})
}
