package main

// The times of a client's certificate: when it starts, when the kubelet
// renews it, and when it expires.

import (
	"testing"
	"testing/synctest"
	"time"
)

// A certificate lasts the shorter of CERTIFICATE_LIFETIME, 168h in the
// tests, and the request's maxExpirationSeconds. It starts clockSkew
// before the signer signed it, so a peer whose clock is behind accepts
// it, and the kubelet renews it at two thirds of its lifetime.
func TestACertificateLastsTheShorterOfTheRequestAndTheSetting(t *testing.T) {
	cases := []struct {
		name    string
		maximum *int32
		want    time.Duration
	}{
		{"a request for a day", new(int32(86400)), 24 * time.Hour},
		{"a request for 30 days", new(int32(30 * 86400)), 168 * time.Hour},
		{"a request with no maximum", nil, 168 * time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				pod := clientPod("media", "player-0", "player")
				request := requestFor(t, pod)
				request.Spec.MaxExpirationSeconds = c.maximum
				request = signedRequest(t, w, pod, request)
				cert := issuedCertificate(t, w, request)

				if got := cert.NotAfter.Sub(cert.NotBefore); got != c.want {
					t.Errorf("the certificate lasts %s, want %s", got, c.want)
				}
				if got := time.Since(cert.NotBefore); got < clockSkew {
					t.Errorf("the certificate started %s ago, want at least %s ago", got, clockSkew)
				}
				if got := request.Status.BeginRefreshAt.Sub(request.Status.NotBefore.Time); got != c.want*2/3 {
					t.Errorf("the kubelet renews the certificate %s after it starts, want %s", got, c.want*2/3)
				}
			})
		})
	}
}

// A peer refuses a chain whose CA has expired, so a certificate ends no
// later than the CA that signed it.
func TestACertificateEndsNoLaterThanItsCA(t *testing.T) {
	now := time.Now()
	ca, err := mintCA(caKeyECDSAP384, 2*time.Hour, now)
	if err != nil {
		t.Fatalf("minting the CA: %v", err)
	}
	pod := clientPod("media", "player-0", "player")
	request := requestFor(t, pod)
	leaf, err := signLeaf(&request, nil, ca, testSettings(), now)
	if err != nil {
		t.Fatalf("signing: %v", err)
	}
	if !leaf.notAfter.Equal(ca.cert.NotAfter) {
		t.Errorf("the certificate expires at %s, want the CA's expiry %s", leaf.notAfter, ca.cert.NotAfter)
	}
}
