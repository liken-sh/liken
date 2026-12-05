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
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// capturePodFake is one capture pod's listener, with the credential
// bundle and the trust bundle that the kubelet writes for it.
type capturePodFake struct {
	pipes    *pipeListener
	readings *captureMetrics
}

// serveCapturePod serves a capture pod on node whose leaf ca signed,
// with the settings of a test. Its taps answer 404, because the test
// needs only to see a request reach a route.
func serveCapturePod(t *testing.T, ca *podcertificatestest.CA, node string) *capturePodFake {
	t.Helper()
	credentials := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system",
		captureServiceAccount, captureServerName(node)))
	readings := newCaptureMetrics("dev")
	handshake, _ := credentialsReporting(podtls.CredentialFile(credentials), readings)
	config := captureTLSConfig(podtls.DefaultSettings(), handshake,
		podtls.TrustFiles(ca.WriteTrust(t)), "liken-system")
	pipes := newPipeListener()
	listener := podtls.Listen(pipes, config, readings.handshakes(listenerCapture))
	serving := &http.Server{Handler: newCaptureServer(readings, 4).handler(), ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = serving.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = serving.Close()
		<-done
	})
	return &capturePodFake{pipes: pipes, readings: readings}
}

// forwarderTo is the API's forwarder, with the identity that ca signs,
// dialing pod.
func forwarderTo(t *testing.T, ca *podcertificatestest.CA, pod *capturePodFake) *forwarder {
	t.Helper()
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	identity.adopt(ca.Authority)
	relay := newForwarder(podtls.DefaultSettings(), identity)
	relay.dial = pod.pipes.dial
	t.Cleanup(func() {
		for _, client := range relay.clients {
			client.CloseIdleConnections()
		}
	})
	return relay
}

// presenting is a client that trusts the capture pods' CA and presents
// offered.
func presenting(t *testing.T, ca *podcertificatestest.CA, pod *capturePodFake, offered ...tls.Certificate) *http.Client {
	transport := &http.Transport{
		DialContext: pod.pipes.dial,
		TLSClientConfig: &tls.Config{
			RootCAs:      ca.Pool(),
			Certificates: offered,
			ServerName:   captureServerName("node-1"),
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

const captureTarget = "https://10.42.0.7:9201/nothing"

func TestTheAPIReachesTheCapturePodOfTheNodeItDials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		pod := serveCapturePod(t, ca, "node-1")

		response, err := forwarderTo(t, ca, pod).forward(t.Context(),
			capturePod{Node: "node-1", IP: "10.42.0.7"}, "/nothing", "", 0)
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
		// The server counts a handshake after the client has its answer.
		synctest.Wait()
		scraped := scrapeHandler(t, captureRegistryHandler(pod.readings))
		for _, want := range []string{
			`audio_tls_handshakes_total{group="X25519MLKEM768",listener="capture"} 1`,
			`audio_capture_ready 1`,
		} {
			if !strings.Contains(scraped, want) {
				t.Errorf("the scrape carries no %q", want)
			}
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
			capturePod{Node: "node-1", IP: "10.42.0.7"}, "/nothing", "", 0)
		var hostname x509.HostnameError
		if !errors.Is(err, ErrCaptureRefused) || !errors.As(err, &hostname) {
			t.Fatalf("forwarding to node-2's pod as node-1 returned %v, want ErrCaptureRefused for the leaf's name", err)
		}
		if hostname.Host != "node-1.audio-capture" {
			t.Errorf("the check named %q, want node-1.audio-capture", hostname.Host)
		}
	})
}

// The capture port refuses in the handshake a client with no
// certificate, a leaf of another ServiceAccount, and a leaf of another
// CA that names audio-api.
func TestTheCapturePortAcceptsOnlyTheAPIsServiceAccount(t *testing.T) {
	cases := []struct {
		name   string
		client func(*testing.T, *podcertificatestest.CA) []tls.Certificate
	}{
		{"no certificate", func(*testing.T, *podcertificatestest.CA) []tls.Certificate { return nil }},
		{"another ServiceAccount", func(t *testing.T, ca *podcertificatestest.CA) []tls.Certificate {
			return []tls.Certificate{clientLeaf(t, ca, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system", "listener"))}
		}},
		{"audio-api of another namespace", func(t *testing.T, ca *podcertificatestest.CA) []tls.Certificate {
			return []tls.Certificate{clientLeaf(t, ca, podcertificates.ServiceAccountLeaf(signerDomain, "default", apiServiceAccount))}
		}},
		{"audio-api from another CA", func(t *testing.T, _ *podcertificatestest.CA) []tls.Certificate {
			other := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
			return []tls.Certificate{clientLeaf(t, other, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system", apiServiceAccount))}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				pod := serveCapturePod(t, ca, "node-1")

				if _, err := presenting(t, ca, pod, c.client(t, ca)...).Get(captureTarget); err == nil {
					t.Fatal("the client reached a route, want a refused handshake")
				}
				// The server counts a handshake after the client has its answer.
				synctest.Wait()
				scraped := scrapeHandler(t, captureRegistryHandler(pod.readings))
				if want := `audio_tls_handshake_failures_total{listener="capture"} 1`; !strings.Contains(scraped, want) {
					t.Errorf("the scrape carries no %q", want)
				}
			})
		})
	}
}

// A probe of a pod whose leaf cannot be read sets the readiness gauge
// and counts no failed tap. A handshake that has no leaf to present
// counts one.
func TestOnlyAHandshakeWithNoLeafCountsAFailure(t *testing.T) {
	readings := newCaptureMetrics("test")
	unreadable := func() (*tls.Certificate, error) { return nil, errors.New("no file") }
	handshake, probe := credentialsReporting(unreadable, readings)

	for range 3 {
		probe()
	}
	_, _ = handshake()
	scraped := scrapeHandler(t, captureRegistryHandler(readings))
	for _, want := range []string{"audio_capture_ready 0", `audio_capture_failures_total{reason="certificate"} 1`} {
		if !strings.Contains(scraped, want) {
			t.Errorf("the scrape carries no %q:\n%s", want, scraped)
		}
	}
}
