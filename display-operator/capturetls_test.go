package main

import (
	"context"
	"crypto/tls"
	"net/http"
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

// startCaptureOnPipe serves handler as the capture server of a node
// does, with the leaf and the trust bundle that the kubelet writes from
// the CA.
func startCaptureOnPipe(t *testing.T, ca *podcertificatestest.CA, node string, handler http.Handler) *pipeListener {
	t.Helper()
	pipe := newPipeListener(t)
	config := podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(ca.WriteCredentials(t, captureLeafFor(t, node))),
		podtls.TrustFiles(ca.WriteTrust(t)), tls.RequireAndVerifyClientCert)
	pipe.serve(t, config, podtls.Observer{}, handler)
	return pipe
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
				pipe := startCaptureOnPipe(t, display, row.leafOn, http.HandlerFunc(servePNG))
				clients := newNodeClients(podtls.DefaultSettings(), identity, pipe.dial)
				client := &sidecarClient{port: sidecarPort, forNode: clients.forNode}
				pod := sidecarPod{Namespace: sidecarNamespace, Name: "display-capture-abc", Node: "node-1", IP: "10.42.0.9", Ready: true}

				resp, cancel, f := client.open(context.Background(), pod, sidecarScreenPath("HDMI-A-1"), nil, 10*time.Second)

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
