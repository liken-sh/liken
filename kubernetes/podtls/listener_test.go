package podtls_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// flakyListener answers its first Accept with EMFILE, as a process at
// its limit of open files does, and then accepts from the pipe.
type flakyListener struct {
	*pipeListener
	failed bool
}

func (l *flakyListener) Accept() (net.Conn, error) {
	if !l.failed {
		l.failed = true
		return nil, &net.OpError{Op: "accept", Net: "pipe", Err: os.NewSyscallError("accept", syscall.EMFILE)}
	}
	return l.pipeListener.Accept()
}

// A temporary error of the inner listener reaches Accept once, as
// net/http's server expects, and the listener keeps accepting.
func TestTheListenerKeepsAcceptingAfterATemporaryError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		pipe := newPipeListener()
		credentials := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "display-api", serverName))
		listener := podtls.Listen(&flakyListener{pipeListener: pipe},
			podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(credentials), nil, tls.NoClientCert), podtls.Observer{})
		defer func() { _ = listener.Close() }()

		_, err := listener.Accept()
		var temporary interface{ Temporary() bool }
		if !errors.As(err, &temporary) || !temporary.Temporary() {
			t.Fatalf("the first Accept answered %v, want the temporary EMFILE", err)
		}
		trust := ca.WriteTrust(t)
		go func() {
			conn := tls.Client(pipe.dial(), podtls.DefaultSettings().ClientConfig(nil, podtls.TrustFiles(trust), serverName))
			_ = conn.HandshakeContext(context.Background())
		}()
		conn, err := listener.Accept()
		if err != nil {
			t.Fatalf("after the temporary error Accept answered %v, want the next connection", err)
		}
		_ = conn.Close()
	})
}

// Close ends a handshake that completed and that no Accept took, and a
// failed inner listener ends Accept with its error.
func TestTheListenerEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		pipe := newPipeListener()
		credentials := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("display.liken.sh", "liken-system", "display-api", serverName))
		listener := podtls.Listen(pipe, podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(credentials), nil, tls.NoClientCert),
			podtls.Observer{})
		if listener.Addr().String() != "pipe" {
			t.Errorf("the listener's address is %s, want the inner listener's", listener.Addr())
		}
		client := tls.Client(pipe.dial(), podtls.DefaultSettings().ClientConfig(nil, podtls.TrustFiles(ca.WriteTrust(t)), serverName))
		if err := client.HandshakeContext(context.Background()); err != nil {
			t.Fatalf("the handshake: %v", err)
		}
		synctest.Wait()

		_ = pipe.Close()
		synctest.Wait()
		conn, err := listener.Accept()
		if conn != nil {
			_ = conn.Close()
			conn, err = listener.Accept()
		}
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("after the inner listener closed Accept answered %v, want net.ErrClosed", err)
		}
		_ = listener.Close()
		if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("after Close Accept answered %v, want net.ErrClosed", err)
		}
		_ = client.Close()
	})
}
