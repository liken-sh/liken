package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// mediaVerified is the connection state after the listener verified a
// leaf of the media CA with the URI SAN.
func mediaVerified(t *testing.T, fixture *apiFixture, uri string) *tls.ConnectionState {
	t.Helper()
	leaf, err := fixture.media.Identity(podcertificates.Leaf{CommonName: "system:serviceaccount:studio:recorder", URI: uri,
		ExtKeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, time.Hour, time.Now())
	mustSucceed(t, err)
	return &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{leaf.Leaf},
		VerifiedChains:   [][]*x509.Certificate{{leaf.Leaf, fixture.media.Issuing.Certificate}},
	}
}

func TestAMediaLeafNamesItsServiceAccount(t *testing.T) {
	fixture := newAPIFixture(t)
	fixture.signMedia(t)

	caller, named := fixture.server.certificateCaller(mediaVerified(t, fixture,
		"spiffe://media.liken.sh/ns/studio/sa/recorder"))

	mustMatch(t, named, true)
	mustMatch(t, caller.User, "system:serviceaccount:studio:recorder")
	mustMatchAll(t, caller.Groups, []string{"system:serviceaccounts", "system:serviceaccounts:studio", "system:authenticated"})
}

// A media leaf whose URI SAN names no ServiceAccount names nobody, and
// its common name is never read as a user, because only a certificate
// of the cluster's authority is read by its subject.
func TestAMediaLeafWithAnotherURINamesNobody(t *testing.T) {
	rows := []string{
		"spiffe://display.liken.sh/ns/studio/sa/recorder",
		"spiffe://media.liken.sh/ns/studio",
		"spiffe://media.liken.sh/ns//sa/recorder",
		"https://media.liken.sh/ns/studio/sa/recorder",
	}
	for _, uri := range rows {
		t.Run(url.PathEscape(uri), func(t *testing.T) {
			fixture := newAPIFixture(t)
			fixture.signMedia(t)

			_, named := fixture.server.certificateCaller(mediaVerified(t, fixture, uri))

			mustMatch(t, named, false)
		})
	}
}

// A certificate of the cluster's authority whose subject looks like a
// ServiceAccount is read by its subject, as the API server reads it.
func TestAClusterCertificateIsReadByItsSubject(t *testing.T) {
	fixture := newAPIFixture(t)
	fixture.signMedia(t)
	authority := fixture.trustedClientAuthority(t)

	caller, named := fixture.server.certificateCaller(authority.verified(t, "jo", []string{"viewers"}))

	mustMatch(t, named, true)
	mustMatch(t, caller.User, "jo")
	mustMatchAll(t, caller.Groups, []string{"viewers"})
}

// A leaf of a media CA that has left the trusted set, after a rotation
// or a compromise, names nobody on a connection that verified it while
// the CA was trusted. Its subject is never read as a kubeconfig
// certificate's, so a forged subject gains no group.
func TestALeafOfARetiredMediaCANamesNobody(t *testing.T) {
	fixture := newAPIFixture(t)
	retired := fixture.signMedia(t)
	forged, err := retired.Identity(podcertificates.Leaf{CommonName: "kubernetes-admin",
		ExtKeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, time.Hour, time.Now())
	mustSucceed(t, err)
	state := &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{forged.Leaf},
		VerifiedChains:   [][]*x509.Certificate{{forged.Leaf, retired.Issuing.Certificate}},
	}
	fixture.signMedia(t)

	_, named := fixture.server.certificateCaller(state)

	mustMatch(t, named, false)
}

// A cluster certificate whose authority the API server has rotated out
// names nobody on a connection that verified it before the rotation.
func TestACertificateOfARotatedClusterAuthorityNamesNobody(t *testing.T) {
	fixture := newAPIFixture(t)
	fixture.signMedia(t)
	old, current := newClientAuthority(t), newClientAuthority(t)
	pool := x509.NewCertPool()
	pool.AddCert(current.certificate)
	fixture.server.anchors.set(pool)

	_, named := fixture.server.certificateCaller(old.verified(t, "admin", []string{"system:masters"}))

	mustMatch(t, named, false)
}
