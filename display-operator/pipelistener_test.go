package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// pipeListener accepts the server ends of net.Pipe connections, so a
// test makes real TLS handshakes with no socket.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener(t *testing.T) *pipeListener {
	l := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	t.Cleanup(func() { _ = l.Close() })
	return l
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

// dial connects to the listener, whatever address the client names.
func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// client is an HTTPS client whose every connection reaches the
// listener, with the TLS configuration given.
func (l *pipeListener) client(config *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: l.dial, TLSClientConfig: config, ForceAttemptHTTP2: true}}
}

// serve serves handler with TLS on the listener until the test ends.
func (l *pipeListener) serve(t *testing.T, config *tls.Config, observer podtls.Observer, handler http.Handler) {
	secured := podtls.Listen(l, config, observer)
	go func() { _ = serveSecured(t.Context(), secured, handler) }()
}

// testIdentity is display-api's own leaf, from the CA.
func testIdentity(t *testing.T, ca *podcertificatestest.CA) *apiIdentity {
	t.Helper()
	identity := &apiIdentity{
		namespace: sidecarNamespace,
		lifetime:  podcertificates.DefaultSettings().LeafLifetime,
		read: func(context.Context) (*podcertificates.Authority, error) {
			return ca.Authority, nil
		},
		now: time.Now,
	}
	if err := identity.load(t.Context()); err != nil {
		t.Fatalf("signing the API's leaf: %v", err)
	}
	return identity
}
