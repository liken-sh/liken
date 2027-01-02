package main

// These tests make real mutual TLS handshakes between the API's
// forwarder and a capture pod's listener, over in-memory pipes, with
// leaves of a test CA in the files that the kubelet writes.

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// serveCapturePod serves a capture pod on node whose leaf ca signed,
// with the files that the kubelet writes for it. Its taps answer 404,
// because the test needs only to see a request reach a route.
func serveCapturePod(t *testing.T, ca *podcertificatestest.CA, node string) *pipeListener {
	t.Helper()
	credentials := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system",
		captureServiceAccount, captureServerName(node)))
	config := podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(credentials),
		podtls.TrustFiles(ca.WriteTrust(t)), tls.RequireAndVerifyClientCert)
	pipes := newPipeListener()
	serving := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = serving.Serve(podtls.Listen(pipes, config, podtls.Observer{}))
	}()
	t.Cleanup(func() {
		_ = serving.Close()
		<-done
	})
	return pipes
}

// forwarderTo is the API's forwarder, with the identity that ca signs,
// dialing pod.
func forwarderTo(t *testing.T, ca *podcertificatestest.CA, pod *pipeListener) *forwarder {
	t.Helper()
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	identity.adopt(ca.Authority)
	relay := newForwarder(identity)
	relay.dial = pod.dial
	t.Cleanup(func() {
		for _, client := range relay.clients {
			client.CloseIdleConnections()
		}
	})
	return relay
}

func TestTheAPIReachesTheCapturePodOfTheNodeItDials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		pod := serveCapturePod(t, ca, "node-1")

		response, err := forwarderTo(t, ca, pod).forward(t.Context(),
			capturePod{Node: "node-1", IP: "10.42.0.7"}, "/nothing", nil, 0)
		if err != nil {
			t.Fatalf("forwarding to the capture pod: %v", err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("the capture pod answered %s, want the 404 of its route table", response.Status)
		}
		if response.TLS.Version != tls.VersionTLS13 || response.TLS.CurveID != tls.X25519MLKEM768 {
			t.Errorf("the private leg negotiated version %x and group %s, want TLS 1.3 and X25519MLKEM768",
				response.TLS.Version, podtls.GroupName(response.TLS.CurveID))
		}
	})
}

// Every capture pod has a leaf of the same CA, so the API checks that
// the leaf names the node it meant to reach. A capture pod on node-2 at
// the address of node-1's pod does not pass as node-1's.
func TestACapturePodOfAnotherNodeIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		pod := serveCapturePod(t, ca, "node-2")

		_, err := forwarderTo(t, ca, pod).forward(t.Context(),
			capturePod{Node: "node-1", IP: "10.42.0.7"}, "/nothing", nil, 0)
		var hostname x509.HostnameError
		if !errors.Is(err, ErrCaptureRefused) || !errors.As(err, &hostname) {
			t.Fatalf("forwarding to node-2's pod as node-1 returned %v, want ErrCaptureRefused for the leaf's name", err)
		}
		if hostname.Host != "node-1.audio-capture" {
			t.Errorf("the check named %q, want node-1.audio-capture", hostname.Host)
		}
	})
}
