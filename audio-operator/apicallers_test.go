package main

import (
	"crypto/tls"
	"crypto/x509"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// callerCAs are the CAs of one test: the cluster's client CA, the
// API's own signer, media's signer, and a CA of the API's signer that
// has retired.
type callerCAs struct {
	cluster             *clientAuthority
	own, media, retired *podcertificatestest.CA
}

func newCallerCAs(t *testing.T) callerCAs {
	return callerCAs{
		cluster: newClientAuthority(t),
		own:     podcertificatestest.NewCA(t, podcertificates.MLDSA87),
		media:   podcertificatestest.NewCA(t, podcertificates.MLDSA87),
		retired: podcertificatestest.NewCA(t, podcertificates.MLDSA87),
	}
}

// trust is the API's trust at the time of a request. The retired CA is
// in no source, as after its last leaf expired or after a compromise
// removed it.
func (c callerCAs) trust() callerTrust {
	return callerTrust{
		cluster: func() []*x509.Certificate { return []*x509.Certificate{c.cluster.certificate} },
		own:     func() []*x509.Certificate { return c.own.Trusted },
		media:   func() []*x509.Certificate { return c.media.Trusted },
	}
}

// signerLeaf is a client leaf of a signer for the URI SAN, which lasts
// one hour.
func signerLeaf(t *testing.T, ca *podcertificatestest.CA, uri string) tls.Certificate {
	t.Helper()
	return clientLeaf(t, ca, podcertificates.Leaf{CommonName: "alice", URI: uri,
		ExtKeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
}

// handshake is the state of a connection whose handshake accepted the
// certificate, when each CA of the test was still trusted.
func (c callerCAs) handshake(t *testing.T, presented tls.Certificate) *tls.ConnectionState {
	t.Helper()
	var chain []*x509.Certificate
	for _, raw := range presented.Certificate {
		cert, err := x509.ParseCertificate(raw)
		if err != nil {
			t.Fatalf("parsing the presented certificate: %v", err)
		}
		chain = append(chain, cert)
	}
	roots := x509.NewCertPool()
	for _, root := range []*x509.Certificate{c.cluster.certificate, c.own.Issuing.Certificate,
		c.media.Issuing.Certificate, c.retired.Issuing.Certificate} {
		roots.AddCert(root)
	}
	verified, err := chain[0].Verify(x509.VerifyOptions{Roots: roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil {
		t.Fatalf("the handshake would refuse the certificate: %v", err)
	}
	return &tls.ConnectionState{PeerCertificates: chain, VerifiedChains: verified}
}

// The API reads a leaf in the form of the CA that verifies it at the
// time of the request. So a leaf from a CA that the API no longer
// trusts names nobody, on a connection that the handshake accepted
// before the CA left the trust.
func TestACallerIsReadInTheFormOfTheCAThatVerifiesIt(t *testing.T) {
	cas := newCallerCAs(t)
	listener := caller{Username: "system:serviceaccount:default:listener",
		Groups: podcertificates.ServiceAccountGroups("default")}
	cases := []struct {
		name      string
		presented func(*testing.T, callerCAs) tls.Certificate
		want      caller
		found     bool
	}{
		{"a cluster certificate names its common name, not its URI SAN",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return c.cluster.leaf(t, "alice", []string{"system:masters"}, "spiffe://audio.liken.sh/ns/default/sa/listener")
			},
			caller{Username: "alice", Groups: []string{"system:masters"}}, true},
		{"a leaf of the API's signer names its ServiceAccount",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return signerLeaf(t, c.own, "spiffe://audio.liken.sh/ns/default/sa/listener")
			}, listener, true},
		{"a leaf of media's signer names its ServiceAccount",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return signerLeaf(t, c.media, "spiffe://media.liken.sh/ns/default/sa/listener")
			}, listener, true},
		{"a leaf of a retired CA names nobody",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return signerLeaf(t, c.retired, "spiffe://audio.liken.sh/ns/default/sa/listener")
			}, caller{}, false},
		{"a leaf of media's signer that names the audio domain names nobody",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return signerLeaf(t, c.media, "spiffe://audio.liken.sh/ns/liken-system/sa/audio-api")
			}, caller{}, false},
		{"a leaf with a path that is not a ServiceAccount names nobody",
			func(t *testing.T, c callerCAs) tls.Certificate {
				return signerLeaf(t, c.own, "spiffe://audio.liken.sh/ns/default/sa/listener/extra")
			}, caller{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, found := cas.trust().caller(cas.handshake(t, c.presented(t, cas)))
			if found != c.found || !reflect.DeepEqual(got, c.want) {
				t.Errorf("the caller is %+v (%t), want %+v (%t)", got, found, c.want, c.found)
			}
		})
	}
}

// An HTTP/2 connection can stay open with requests on it past the end
// of the leaf that its handshake accepted. The leaf then names nobody.
func TestALeafPastItsEndNamesNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cas := newCallerCAs(t)
		state := cas.handshake(t, signerLeaf(t, cas.own, "spiffe://audio.liken.sh/ns/default/sa/listener"))
		time.Sleep(2 * time.Hour)

		if got, found := cas.trust().caller(state); found {
			t.Errorf("a leaf one hour past its end named %+v", got)
		}
	})
}
