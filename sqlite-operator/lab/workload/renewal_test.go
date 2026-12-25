package main

import (
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

func TestRenewedLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		client := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "liken-system", "peer", "node-2.sqlite-peer"))
		trust := ca.WriteTrust(t)
		handshake := func() leaf {
			server := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "liken-system", "peer", "node-1.sqlite-peer"))
			cfg := podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(server), podtls.TrustFiles(trust), tls.RequireAndVerifyClientCert)
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			done := make(chan error, 1)
			go func() { done <- tls.Server(b, cfg).HandshakeContext(t.Context()) }()
			got, err := observe(a, client, trust, "node-1.sqlite-peer")
			must(t, err)
			// Bound the server side even if a broken client never sends a leaf.
			select {
			case err := <-done:
				must(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("server handshake timed out")
			}
			return got
		}
		old := handshake()
		next := handshake()
		if old.Serial == next.Serial || next.Expires <= time.Now().Unix() {
			t.Fatal(old, next)
		}
	})
}

// The server trusts only the new CA, and the client still has a leaf of the
// old one.
func TestALeafOfTheOldCAIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old, next := podcertificatestest.NewCA(t, podcertificates.ECDSAP384), podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		leafFor := func(node string) podcertificates.Leaf {
			return podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "liken-system", "peer", node+".sqlite-peer")
		}
		cfg := podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(next.WriteCredentials(t, leafFor("node-1"))),
			podtls.TrustFiles(next.WriteTrust(t)), tls.RequireAndVerifyClientCert)
		a, b := net.Pipe()
		defer a.Close()
		go func() {
			defer b.Close()
			_ = tls.Server(b, cfg).HandshakeContext(t.Context())
		}()
		got, err := observe(a, old.WriteCredentials(t, leafFor("node-2")), next.WriteTrust(t), "node-1.sqlite-peer")
		if !errors.Is(err, errRefused) || got.Authority == "" {
			t.Fatal(got, err)
		}
	})
}

// The agent has one link from each node, so the real agent of the probe's node
// takes the place of the probe when it connects again.
func TestAServerThatEndsTheLinkAcceptedTheLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		leafFor := func(node string) podcertificates.Leaf {
			return podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "liken-system", "peer", node+".sqlite-peer")
		}
		cfg := podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(ca.WriteCredentials(t, leafFor("node-1"))),
			podtls.TrustFiles(ca.WriteTrust(t)), tls.RequireAndVerifyClientCert)
		a, b := net.Pipe()
		defer a.Close()
		go func() {
			defer b.Close()
			_ = tls.Server(b, cfg).HandshakeContext(t.Context())
		}()
		got, err := observe(a, ca.WriteCredentials(t, leafFor("node-2")), ca.WriteTrust(t), "node-1.sqlite-peer")
		must(t, err)
		if got.Authority == "" {
			t.Fatal(got)
		}
	})
}
