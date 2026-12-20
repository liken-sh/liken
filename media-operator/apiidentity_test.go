package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// apiLeaf is the leaf that media-api signs for itself in liken-system.
func apiLeaf() podcertificates.Leaf {
	return podcertificates.ServiceAccountLeaf(mediaSignerDomain, defaultAPINamespace, apiServiceAccount,
		apiServiceNames(defaultAPINamespace)...)
}

// signedIdentity is an identity that has signed its leaf from the CA,
// as after its first read of the Secret.
func signedIdentity(t *testing.T, ca *podcertificatestest.CA) *apiIdentity {
	t.Helper()
	identity := newAPIIdentity(nil, defaultAPINamespace, 168*time.Hour, nil, func(string) {})
	leaf, err := ca.Identity(apiLeaf(), 168*time.Hour, time.Now())
	mustSucceed(t, err)
	identity.leaf, identity.signer, identity.trusted = &leaf, ca.Issuing.Certificate, ca.Trusted
	return identity
}

// signMedia gives the fixture's server a leaf from a new ML-DSA-87
// media CA, and answers the CA.
func (f *apiFixture) signMedia(t *testing.T) *podcertificatestest.CA {
	t.Helper()
	f.media = podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	f.server.identity = signedIdentity(t, f.media)
	return f.media
}

// caSecret is the Secret media-api-ca as the signer writes it, with the
// CA that signs now.
type caSecret struct {
	Metadata ObjectMeta        `json:"metadata"`
	Data     map[string][]byte `json:"data"`
}

func seedCA(t *testing.T, api *coreAPI, ca *podcertificatestest.CA) {
	t.Helper()
	key, err := x509.MarshalPKCS8PrivateKey(ca.Issuing.Key)
	mustSucceed(t, err)
	api.seed(t, "secrets/"+mediaCASecretName, caSecret{
		Metadata: ObjectMeta{Name: mediaCASecretName, Namespace: defaultAPINamespace, ResourceVersion: ca.Issuing.Serial()},
		Data: map[string][]byte{
			"issuing.crt": podcertificates.EncodeCertificates(ca.Issuing.Certificate),
			"issuing.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
		},
	})
}

// followIdentity runs the identity's watch against the fake until the
// test ends.
func followIdentity(t *testing.T, api *coreAPI, identity *apiIdentity) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		stop()
		<-done
	})
	go func() {
		defer close(done)
		identity.follow(ctx, testWatcher(t, api.handler()))
	}()
	synctest.Wait()
}

// chainsTo checks the identity's leaf against the CA for a name, with
// the usage that a caller checks.
func chainsTo(t *testing.T, identity *apiIdentity, ca *podcertificatestest.CA, name string, usage x509.ExtKeyUsage) error {
	t.Helper()
	leaf, err := identity.certificate()
	mustSucceed(t, err)
	_, err = leaf.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{usage}})
	return err
}

func TestTheIdentityWaitsForTheCAAndThenSignsItsLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		lines := &reportedLines{}
		metrics := newAPIMetrics("test")
		identity := newAPIIdentity(testAPIClient(t, api.handler()), defaultAPINamespace, 168*time.Hour, metrics, lines.report)
		followIdentity(t, api, identity)

		_, err := identity.certificate()
		mustFail(t, err)
		mustMatch(t, lines.count(), 1)

		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		seedCA(t, api, ca)
		synctest.Wait()

		<-identity.signed
		for _, name := range []string{"media-api", "media-api.liken-system.svc", "localhost"} {
			mustSucceed(t, chainsTo(t, identity, ca, name, x509.ExtKeyUsageServerAuth))
		}
		mustSucceed(t, chainsTo(t, identity, ca, "", x509.ExtKeyUsageClientAuth))
		leaf, _ := identity.certificate()
		mustMatch(t, leaf.Leaf.URIs[0].String(), "spiffe://media.liken.sh/ns/liken-system/sa/media-api")
		mustMatch(t, metrics.notAfter.Load(), leaf.Leaf.NotAfter.Unix())
		mustMatch(t, identity.isMediaCA(ca.Issuing.Certificate), true)
	})
}

func TestTheIdentitySignsAgainFromANewCA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		first, second := podcertificatestest.NewCA(t, podcertificates.ECDSAP384), podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		seedCA(t, api, first)
		identity := newAPIIdentity(testAPIClient(t, api.handler()), defaultAPINamespace, 168*time.Hour, nil, func(string) {})
		followIdentity(t, api, identity)

		seedCA(t, api, second)
		synctest.Wait()

		mustSucceed(t, chainsTo(t, identity, second, "localhost", x509.ExtKeyUsageServerAuth))
		mustMatch(t, identity.isMediaCA(first.Issuing.Certificate), false)
	})
}

// The leaf is signed again at two thirds of its lifetime, with no
// change to the Secret.
func TestTheIdentitySignsAgainAtItsRefreshTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		seedCA(t, api, podcertificatestest.NewCA(t, podcertificates.ECDSAP384))
		identity := newAPIIdentity(testAPIClient(t, api.handler()), defaultAPINamespace, 3*time.Hour, nil, func(string) {})
		followIdentity(t, api, identity)
		before, err := identity.certificate()
		mustSucceed(t, err)

		time.Sleep(2 * time.Hour)
		synctest.Wait()

		after, err := identity.certificate()
		mustSucceed(t, err)
		mustMatch(t, after.Leaf.NotAfter.After(before.Leaf.NotAfter), true)
	})
}

func TestIdentityRetriesABrokenAuthorityWithoutLosingItsLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		lines := &reportedLines{}
		identity := newAPIIdentity(testAPIClient(t, api.handler()), defaultAPINamespace, 168*time.Hour, newAPIMetrics("test"), lines.report)
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		seedCA(t, api, ca)
		identity.refresh(t.Context(), time.Now())
		api.seed(t, "secrets/"+mediaCASecretName, caSecret{Data: map[string][]byte{"issuing.crt": []byte("invalid")}})
		when := identity.refresh(t.Context(), time.Now())
		mustMatch(t, when, time.Now().Add(identityRetryWait))
		mustSucceed(t, chainsTo(t, identity, ca, apiServiceNames(defaultAPINamespace)[0], x509.ExtKeyUsageServerAuth))
	})
}
