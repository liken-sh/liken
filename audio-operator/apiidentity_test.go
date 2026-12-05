package main

import (
	"crypto/x509"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

func TestTheAPIsLeafNamesTheServiceAndLocalhost(t *testing.T) {
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	var expiry time.Time
	identity.signed = func(at time.Time) { expiry = at }
	identity.adopt(ca.Authority)

	pair, err := identity.certificate()
	if err != nil {
		t.Fatalf("signing the API's leaf: %v", err)
	}
	for _, name := range []string{"audio-api", "audio-api.liken-system.svc", "audio-api.liken-system.svc.cluster.local", "localhost"} {
		if !slices.Contains(pair.Leaf.DNSNames, name) {
			t.Errorf("the leaf names %v, want %s among them", pair.Leaf.DNSNames, name)
		}
	}
	if got := pair.Leaf.URIs[0].String(); got != "spiffe://audio.liken.sh/ns/liken-system/sa/audio-api" {
		t.Errorf("the leaf's URI SAN is %q", got)
	}
	usages := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	for _, usage := range usages {
		if !slices.Contains(pair.Leaf.ExtKeyUsage, usage) {
			t.Errorf("the leaf has the usages %v, want server and client", pair.Leaf.ExtKeyUsage)
		}
	}
	if !expiry.Equal(pair.Leaf.NotAfter) {
		t.Errorf("the expiry gauge got %s, want the leaf's end %s", expiry, pair.Leaf.NotAfter)
	}
}

func TestAnAPIWithNoCAHasNoLeafAndIsNotReady(t *testing.T) {
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	if _, err := identity.certificate(); !errors.Is(err, podcertificates.ErrNoCA) {
		t.Errorf("the API signed with no CA: %v, want ErrNoCA", err)
	}
	if identity.ready() {
		t.Error("the API is ready with no CA")
	}
}

// A new CA that signs replaces the leaf at once. The same CA, with more
// CAs trusted beside it, keeps the leaf.
func TestOnlyANewIssuingCAReplacesTheLeaf(t *testing.T) {
	first, second := podcertificatestest.NewCA(t, podcertificates.MLDSA87), podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	identity.adopt(first.Authority)
	before, _ := identity.certificate()

	identity.adopt(&podcertificates.Authority{Issuing: first.Issuing,
		Trusted: []*x509.Certificate{first.Issuing.Certificate, second.Issuing.Certificate}})
	if same, _ := identity.certificate(); same != before {
		t.Error("a change of the trusted CAs alone replaced the leaf")
	}

	identity.adopt(second.Authority)
	after, err := identity.certificate()
	if err != nil {
		t.Fatalf("signing from the second CA: %v", err)
	}
	if err := after.Leaf.CheckSignatureFrom(second.Issuing.Certificate); err != nil {
		t.Errorf("the leaf after the change is not the second CA's: %v", err)
	}
}

func TestTheLeafIsSignedAgainAfterTwoThirdsOfItsLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		identity := newAPIIdentity("liken-system", 168*time.Hour)
		identity.adopt(ca.Authority)
		first, _ := identity.certificate()

		// The leaf starts a minute in the past, so two thirds of 168
		// hours, 112 hours, ends 111 hours and 59 minutes from now.
		time.Sleep(111 * time.Hour)
		if same, _ := identity.certificate(); same != first {
			t.Error("the leaf was replaced before two thirds of its life")
		}
		time.Sleep(time.Hour)
		if again, _ := identity.certificate(); again == first {
			t.Error("the leaf was kept after two thirds of its life")
		}
	})
}
