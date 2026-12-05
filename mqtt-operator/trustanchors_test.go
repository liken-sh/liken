package main

// The CAs of an external Broker, as the API server accepts them in a
// ClusterTrustBundle. A ConfigMap can contain certificates that Go and
// OpenSSL accept as trust anchors and that the API server refuses in a
// bundle, and fakebundles_test.go makes the fake refuse them too.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// selfSignedServer is the certificate of a broker that signs its own
// certificate, as an external broker often does: it has no CA bit, and
// it is its own trust anchor.
func selfSignedServer(t *testing.T) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("making the key: %v", err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "broker.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"broker.example"},
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("signing: %v", err)
	}
	return testCA{pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		server: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}}
}

// caListedTwice is a ConfigMap's CA written twice, as a concatenated
// chain can have it.
func caListedTwice(t *testing.T) testCA {
	ca := newTestCA(t)
	ca.pem += ca.pem
	return ca
}

// A CA listed twice adds nothing to the CAs that a client trusts, so
// the operator publishes it once. A certificate that is not a CA cannot
// be in a bundle, so the operator writes no bundle and says which
// certificate it is.
func TestTheCABundleOfAnExternalBrokerIsOneTheAPIServerAccepts(t *testing.T) {
	cases := []struct {
		name       string
		makeCA     func(t *testing.T) testCA
		wantStatus conditions.Status
		wantReason string
		wantBundle bool
	}{
		{"a CA listed twice", caListedTwice, conditions.True, reasonPublished, true},
		{"a self-signed server certificate", selfSignedServer, conditions.False, reasonNotACertificateAuthority, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				ca := c.makeCA(t)
				w.network.listen("broker.example:8883", (&fakeMQTT{tls: &tls.Config{Certificates: []tls.Certificate{ca.server}}}).serve)
				w.putCAConfigMap(ca)
				w.putBroker(tlsBroker("house"))
				w.waitForIdle()

				house := w.broker(t, "media", "house")
				published := conditionOf(t, house, conditionTrustPublished)
				if published.Status != c.wantStatus || published.Reason != c.wantReason {
					t.Errorf("%s is %s %s %q, want %s %s", conditionTrustPublished, published.Status, published.Reason, published.Message, c.wantStatus, c.wantReason)
				}
				if _, found := externalBundle(t, w); found != c.wantBundle {
					t.Errorf("the ClusterTrustBundle %s exists: %v, want %v", houseBundleName, found, c.wantBundle)
				}
			})
		})
	}
}

func TestABundleHasEachCAOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		ca := caListedTwice(t)
		w.putCAConfigMap(ca)
		w.putBroker(tlsBroker("house"))
		w.waitForIdle()

		bundle, _ := externalBundle(t, w)
		if once := ca.pem[:len(ca.pem)/2]; bundle.Spec.TrustBundle != once {
			t.Errorf("the bundle has\n%s\nwant the CA of the ConfigMap broker-ca once\n%s", bundle.Spec.TrustBundle, once)
		}
	})
}
