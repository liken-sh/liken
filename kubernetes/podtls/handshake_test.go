package podtls_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// pipeListener accepts the server ends of net.Pipe connections, because
// a socket stops the clock of a synctest bubble.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }

func (l *pipeListener) dial() net.Conn {
	client, server := net.Pipe()
	l.conns <- server
	return client
}

// server is a podtls server on a pipe listener, which records what its
// observer received.
type server struct {
	pipe        *pipeListener
	credentials string
	trust       string

	mutex      sync.Mutex
	handshakes []tls.ConnectionState
	failures   []error
}

const serverName = "display-api.liken-system.svc"

// startServer serves a leaf of the CA for serverName, and requires a
// client leaf of the CA. Each connection that it accepts is closed.
func startServer(t *testing.T, ca *podcertificatestest.CA, settings podtls.Settings) *server {
	s := &server{pipe: newPipeListener(),
		credentials: ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "display-api", serverName)),
		trust:       ca.WriteTrust(t)}
	config := settings.ServerConfig(podtls.CredentialFile(s.credentials), podtls.TrustFiles(s.trust), tls.RequireAndVerifyClientCert)
	listener := podtls.Listen(s.pipe, config, podtls.Observer{
		Handshake: func(state tls.ConnectionState) {
			s.mutex.Lock()
			s.handshakes = append(s.handshakes, state)
			s.mutex.Unlock()
		},
		Failed: func(err error) { s.mutex.Lock(); s.failures = append(s.failures, err); s.mutex.Unlock() },
	})
	accepting := make(chan struct{})
	go func() {
		defer close(accepting)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-accepting
	})
	return s
}

// connect makes one handshake with the client's settings and leaf, and
// answers the client's connection state and error, after the server has
// recorded its result.
func (s *server) connect(t *testing.T, settings podtls.Settings, credentials string, trust string, name string) (tls.ConnectionState, error) {
	var certificate func() (*tls.Certificate, error)
	if credentials != "" {
		certificate = podtls.CredentialFile(credentials)
	}
	conn := tls.Client(s.pipe.dial(), settings.ClientConfig(certificate, podtls.TrustFiles(trust), name))
	defer func() { _ = conn.Close() }()
	err := conn.HandshakeContext(context.Background())
	state := conn.ConnectionState()
	_ = conn.Close()
	synctest.Wait()
	return state, err
}

func (s *server) observed() ([]tls.ConnectionState, []error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.handshakes, s.failures
}

func clientLeaf() podcertificates.Leaf {
	return podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "media-api")
}

func settingsOf(t *testing.T, groups string) podtls.Settings {
	settings, err := podtls.ReadSettings(variables("", groups))
	if err != nil {
		t.Fatalf("reading the settings %q: %v", groups, err)
	}
	return settings
}

// With the default settings, a server and a client with P-384 leaves
// negotiate TLS 1.3 and X25519MLKEM768, under a CA of either key type.
func TestTheDefaultHandshakeIsTLS13WithX25519MLKEM768(t *testing.T) {
	for _, keyType := range []string{podcertificates.MLDSA87, podcertificates.ECDSAP384} {
		t.Run(keyType, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, keyType)
				s := startServer(t, ca, podtls.DefaultSettings())

				_, err := s.connect(t, podtls.DefaultSettings(), ca.WriteCredentials(t, clientLeaf()), ca.WriteTrust(t), serverName)
				if err != nil {
					t.Fatalf("the handshake: %v", err)
				}
				handshakes, failures := s.observed()
				if len(handshakes) != 1 || len(failures) != 0 {
					t.Fatalf("the server observed %d handshakes and the failures %v, want 1 and none", len(handshakes), failures)
				}
				if handshakes[0].Version != tls.VersionTLS13 || podtls.GroupName(handshakes[0].CurveID) != "X25519MLKEM768" {
					t.Errorf("the handshake negotiated version %x and %s, want TLS 1.3 and X25519MLKEM768",
						handshakes[0].Version, podtls.GroupName(handshakes[0].CurveID))
				}
				if got := handshakes[0].PeerCertificates[0].URIs[0].String(); got != "spiffe://display.liken.sh/ns/liken-system/sa/media-api" {
					t.Errorf("the server verified the client %s, want media-api's URI SAN", got)
				}
			})
		})
	}
}

// A client that offers only a classical group fails against the
// default, and the server counts the failure. When the owner adds the
// group to the server's setting, the same client connects with it.
func TestAClassicalClientConnectsOnlyAfterTheSettingAddsItsGroup(t *testing.T) {
	cases := []struct {
		name         string
		serverGroups string
		wantFailures int
	}{
		{"the default groups", "", 1},
		{"x25519 added", "X25519MLKEM768,x25519", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				s := startServer(t, ca, settingsOf(t, c.serverGroups))

				_, _ = s.connect(t, settingsOf(t, "x25519"), ca.WriteCredentials(t, clientLeaf()), ca.WriteTrust(t), serverName)
				handshakes, failures := s.observed()
				if len(failures) != c.wantFailures || len(handshakes) != 1-c.wantFailures {
					t.Fatalf("the server observed %d handshakes and the failures %v, want %d failures", len(handshakes), failures, c.wantFailures)
				}
				if c.wantFailures == 0 && podtls.GroupName(handshakes[0].CurveID) != "x25519" {
					t.Errorf("the handshake negotiated %s, want x25519", podtls.GroupName(handshakes[0].CurveID))
				}
			})
		})
	}
}

// The server refuses a client with no leaf and a client whose leaf
// another CA signed, and the client refuses a server whose leaf does
// not name the address it dialed or comes from another CA.
func TestAHandshakeFailsWithoutALeafOfTheCA(t *testing.T) {
	cases := []struct {
		name        string
		noLeaf      bool
		otherCA     bool
		otherTrust  bool
		serverName  string
		wantFailure string
	}{
		{name: "a client with no leaf", noLeaf: true, serverName: serverName, wantFailure: "server"},
		{name: "a client leaf of another CA", otherCA: true, serverName: serverName, wantFailure: "server"},
		{name: "another server name", serverName: "audio-api", wantFailure: "client"},
		{name: "a server of another CA", otherTrust: true, serverName: serverName, wantFailure: "client"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
				other := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
				s := startServer(t, ca, podtls.DefaultSettings())
				signer, trust := ca, ca
				if c.otherCA {
					signer = other
				}
				if c.otherTrust {
					trust = other
				}
				credentials := ""
				if !c.noLeaf {
					credentials = signer.WriteCredentials(t, clientLeaf())
				}

				_, err := s.connect(t, podtls.DefaultSettings(), credentials, trust.WriteTrust(t), c.serverName)
				handshakes, failures := s.observed()
				if c.wantFailure == "client" && err == nil {
					t.Errorf("the client completed the handshake, want a refused server leaf")
				}
				if c.wantFailure == "server" && (len(failures) != 1 || len(handshakes) != 0) {
					t.Errorf("the server observed %d handshakes and the failures %v, want one failure", len(handshakes), failures)
				}
			})
		})
	}
}

// The kubelet replaces the credential bundle and the trust bundle in
// place, and the next handshake presents the new leaf with no restart.
func TestTheNextHandshakeReadsTheFilesThatTheKubeletReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		next := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		s := startServer(t, ca, podtls.DefaultSettings())
		clientCredentials := ca.WriteCredentials(t, clientLeaf())
		clientTrust := ca.WriteTrust(t)

		both := append(ca.Trust(), next.Trust()...)
		for _, write := range []struct {
			path     string
			contents []byte
		}{
			{s.credentials, next.Credentials(t, podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "display-api", serverName))},
			{s.trust, both},
			{clientTrust, both},
		} {
			if err := os.WriteFile(write.path, write.contents, 0o600); err != nil {
				t.Fatalf("replacing %s: %v", write.path, err)
			}
		}

		state, err := s.connect(t, podtls.DefaultSettings(), clientCredentials, clientTrust, serverName)
		if err != nil {
			t.Fatalf("the handshake after the CA changed: %v", err)
		}
		if _, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: next.Pool(), DNSName: serverName}); err != nil {
			t.Errorf("the server presented a leaf that the new CA did not sign: %v", err)
		}
	})
}

func TestTheFilesNameWhatTheyLack(t *testing.T) {
	directory := t.TempDir()
	notPEM := directory + "/not.pem"
	if err := os.WriteFile(notPEM, []byte("not PEM"), 0o600); err != nil {
		t.Fatalf("writing %s: %v", notPEM, err)
	}
	cases := []struct {
		name string
		read func() error
		want string
	}{
		{"a missing credential bundle", func() error { _, err := podtls.CredentialFile(directory + "/none.pem")(); return err }, "no such file"},
		{"a credential bundle with no key", func() error { _, err := podtls.CredentialFile(notPEM)(); return err }, "reading the credential bundle"},
		{"trust files with no CA", func() error { _, err := podtls.TrustFiles(directory+"/none.pem", notPEM)(); return err }, "contain no CA certificate"},
		{"a trust path that is a directory", func() error { _, err := podtls.TrustFiles(directory)(); return err }, "is a directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.read(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the read answered %v, want an error that contains %q", err, c.want)
			}
		})
	}
}

// The client checks the server's leaf against the name that the
// handshake sends. net/http clones a configuration with no ServerName
// and sets the URL's host, and the check must use that host. A client
// with no name at all refuses every server.
func TestTheClientChecksTheNameItDialed(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		dialed     string
		wantError  bool
	}{
		{"the configured name", serverName, "", false},
		{"a name that net/http sets", "", serverName, false},
		{"another name that net/http sets", "", "audio-api", true},
		{"no name", "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
				s := startServer(t, ca, podtls.DefaultSettings())
				config := podtls.DefaultSettings().ClientConfig(podtls.CredentialFile(ca.WriteCredentials(t, clientLeaf())),
					podtls.TrustFiles(ca.WriteTrust(t)), c.configured)
				if c.dialed != "" {
					config = config.Clone()
					config.ServerName = c.dialed
				}
				conn := tls.Client(s.pipe.dial(), config)
				err := conn.HandshakeContext(context.Background())
				_ = conn.Close()
				synctest.Wait()
				if (err != nil) != c.wantError {
					t.Errorf("the handshake answered %v, want an error: %v", err, c.wantError)
				}
			})
		})
	}
}

// A file that cannot be read at a handshake fails that handshake, on
// either side, and a server that sends its CA after its leaf passes.
func TestAHandshakeReadsItsFilesOrFails(t *testing.T) {
	cases := []struct {
		name      string
		edit      func(t *testing.T, s *server, ca *podcertificatestest.CA, clientTrust string)
		wantError bool
	}{
		{"the server's credentials removed", func(_ *testing.T, s *server, _ *podcertificatestest.CA, _ string) { _ = os.Remove(s.credentials) }, true},
		{"the server's trust removed", func(_ *testing.T, s *server, _ *podcertificatestest.CA, _ string) { _ = os.Remove(s.trust) }, true},
		{"the client's trust removed", func(_ *testing.T, _ *server, _ *podcertificatestest.CA, trust string) { _ = os.Remove(trust) }, true},
		{"a server that sends its chain", func(t *testing.T, s *server, ca *podcertificatestest.CA, _ string) {
			chain := append(ca.Credentials(t, podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "display-api", serverName)), ca.Trust()...)
			if err := os.WriteFile(s.credentials, chain, 0o600); err != nil {
				t.Fatalf("writing the chain: %v", err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
				s := startServer(t, ca, podtls.DefaultSettings())
				trust := ca.WriteTrust(t)
				c.edit(t, s, ca, trust)

				_, err := s.connect(t, podtls.DefaultSettings(), ca.WriteCredentials(t, clientLeaf()), trust, serverName)
				_, failures := s.observed()
				if got := err != nil || len(failures) > 0; got != c.wantError {
					t.Errorf("the handshake answered %v and the server observed %v, want a failure: %v", err, failures, c.wantError)
				}
			})
		})
	}
}
