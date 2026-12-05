package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// captureLeafFor is the leaf that the signer issues to the
// display-capture pod on the node.
func captureLeafFor(t *testing.T, node string) podcertificates.Leaf {
	t.Helper()
	leaf, _, refusal, err := chooseLeaf(sidecarNamespace, sidecarNamespace, node, captureServiceAccount, nil)
	if err != nil || refusal != "" {
		t.Fatalf("choosing the capture leaf: %v %s", err, refusal)
	}
	return leaf
}

// startCaptureOnPipe serves handler on the capture listener of a node,
// with the leaf and the trust bundle that the kubelet writes from the
// CA. It returns the listener and the metrics of its handshakes.
func startCaptureOnPipe(t *testing.T, ca *podcertificatestest.CA, node string, handler http.Handler) (*pipeListener, *captureMetrics) {
	t.Helper()
	pipe := newPipeListener(t)
	readings := newCaptureMetrics(captureComponent, version, func() bool { return true })
	config := captureServerTLS(podtls.DefaultSettings(), podtls.CredentialFile(ca.WriteCredentials(t, captureLeafFor(t, node))),
		podtls.TrustFiles(ca.WriteTrust(t)), sidecarNamespace)
	pipe.serve(t, config, readings.handshakes().observer(captureListener), handler)
	return pipe, readings
}

// The capture port refuses every client but display-api in the
// handshake, before any route runs.
func TestTheCapturePortAdmitsOnlyDisplayAPI(t *testing.T) {
	apiLeaf := podcertificates.ServiceAccountLeaf(signerDomain, sidecarNamespace, apiServiceName, serviceNames(sidecarNamespace)...)
	cases := []struct {
		name    string
		offered func(t *testing.T, display, foreign *podcertificatestest.CA) []tls.Certificate
		admit   bool
	}{
		{"no certificate", func(*testing.T, *podcertificatestest.CA, *podcertificatestest.CA) []tls.Certificate { return nil }, false},
		{"a client leaf of another ServiceAccount", func(t *testing.T, display, foreign *podcertificatestest.CA) []tls.Certificate {
			return []tls.Certificate{leafOf(t, display, podcertificates.ServiceAccountLeaf(signerDomain, "kiosk", "viewer"))}
		}, false},
		{"display-api's name from another CA", func(t *testing.T, display, foreign *podcertificatestest.CA) []tls.Certificate {
			return []tls.Certificate{leafOf(t, foreign, apiLeaf)}
		}, false},
		{"display-api", func(t *testing.T, display, foreign *podcertificatestest.CA) []tls.Certificate {
			return []tls.Certificate{leafOf(t, display, apiLeaf)}
		}, true},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// A certificate is valid from the time of the bubble's clock,
				// so each CA is minted inside the bubble.
				display, foreign := podcertificatestest.NewCA(t, podcertificates.MLDSA87), podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				pipe, readings := startCaptureOnPipe(t, display, "node-1", http.HandlerFunc(servePNG))
				client := pipe.client(&tls.Config{RootCAs: display.Pool(), ServerName: nodeServerName("node-1"),
					Certificates: row.offered(t, display, foreign)})

				resp, err := client.Get("https://10.42.0.9:9201" + capturePrivatePath("HDMI-A-1", "png"))

				if err == nil {
					_ = resp.Body.Close()
				}
				synctest.Wait()
				if (err == nil) != row.admit {
					t.Errorf("the client was admitted: %v, want %t", err, row.admit)
				}
				failures := `display_tls_handshake_failures_total{listener="capture"} 0`
				if scrape := scrapeHandler(t, processHandler(readings.registry, nil)); strings.Contains(scrape, failures) != row.admit {
					t.Errorf("the scrape has the line %s: %t, want %t", failures, !row.admit, row.admit)
				}
			})
		})
	}
}

// The probes and the scrape need no certificate, so they are on the
// plain metrics port.
func TestTheMetricsPortServesTheProbesWithNoCertificate(t *testing.T) {
	readings := newCaptureMetrics(captureComponent, version, func() bool { return true })
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		if status := statusOf(t, processHandler(readings.registry, func() bool { return true }), path); status != http.StatusOK {
			t.Errorf("%s answered %d with no certificate, want 200", path, status)
		}
	}
}

// The API checks that the capture server's leaf names the node of the
// pod that it dialed. A capture pod on another node cannot answer for
// this node's screen.
func TestTheAPIRefusesACaptureServerOfAnotherNode(t *testing.T) {
	cases := []struct {
		name   string
		leafOn string
		served bool
	}{
		{"the pod's own node", "node-1", true},
		{"another node", "node-2", false},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				display := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				identity := testIdentity(t, display)
				pipe, _ := startCaptureOnPipe(t, display, row.leafOn, http.HandlerFunc(servePNG))
				clients := newNodeClients(podtls.DefaultSettings(), identity, pipe.dial)
				client := &sidecarClient{port: sidecarPort, forNode: clients.forNode}
				pod := sidecarPod{Namespace: sidecarNamespace, Name: "display-capture-abc", Node: "node-1", IP: "10.42.0.9", Ready: true}

				resp, cancel, f := client.open(context.Background(), pod, capturePrivatePath("HDMI-A-1", "png"), "", 10*time.Second)

				if f == nil {
					drain(resp.Body)
					cancel()
				}
				if (f == nil) != row.served {
					t.Fatalf("the capture was served: %v, want %t", f, row.served)
				}
				if !row.served && (f.status != http.StatusServiceUnavailable || !strings.Contains(f.detail, "another node")) {
					t.Errorf("the refusal is %d %q, want a 503 that names another node", f.status, f.detail)
				}
			})
		})
	}
}

// The API keeps one client for each node, so a connection that it
// opened to one node's capture server never carries a request for
// another node's screen.
func TestTheAPIKeepsOneClientForEachNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		identity := testIdentity(t, podcertificatestest.NewCA(t, podcertificates.MLDSA87))
		clients := newNodeClients(podtls.DefaultSettings(), identity, newPipeListener(t).dial)

		first, again, other := clients.forNode("node-1"), clients.forNode("node-1"), clients.forNode("node-2")

		if first != again {
			t.Error("the API built a second client for node-1")
		}
		if first == other {
			t.Error("node-1 and node-2 share a client")
		}
	})
}

// A leaf of the signer has one URI SAN, so the capture port refuses a
// leaf that names display-api beside another URI.
func TestTheCapturePortAdmitsOnlyALeafWithOneURI(t *testing.T) {
	admitted := podcertificates.ServiceAccountURI(signerDomain, sidecarNamespace, apiServiceName)
	cases := []struct {
		name  string
		uris  []string
		admit bool
	}{
		{"display-api alone", []string{admitted}, true},
		{"display-api and another", []string{admitted, "spiffe://display.liken.sh/ns/kiosk/sa/viewer"}, false},
		{"another alone", []string{"spiffe://display.liken.sh/ns/kiosk/sa/viewer"}, false},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			leaf := &x509.Certificate{}
			for _, raw := range row.uris {
				parsed, err := url.Parse(raw)
				if err != nil {
					t.Fatalf("parsing %s: %v", raw, err)
				}
				leaf.URIs = append(leaf.URIs, parsed)
			}
			state := tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf}}}

			if err := onlyClient(state, admitted); (err == nil) != row.admit {
				t.Errorf("the leaf was admitted: %v, want %t", err, row.admit)
			}
		})
	}
}
