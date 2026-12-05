package podcertificatestest_test

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// The credential bundle is a key and a leaf that tls.X509KeyPair reads
// from one file, as a program reads the kubelet's, and the leaf
// verifies against the trust bundle.
func TestTheCredentialsVerifyAgainstTheTrustBundle(t *testing.T) {
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	bundle, err := os.ReadFile(ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf("test.liken.sh", "media", "player")))
	if err != nil {
		t.Fatalf("reading the credential bundle: %v", err)
	}
	pair, err := tls.X509KeyPair(bundle, bundle)
	if err != nil {
		t.Fatalf("reading the credential bundle: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.Trust())
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("the leaf does not verify against the trust bundle: %v", err)
	}
}

// The request names the pod as the kubelet does, with a CSR that parses.
func TestTheRequestNamesThePod(t *testing.T) {
	pod := podcertificatestest.Pod("media", "player-0", "player", "test.liken.sh/client")
	request := podcertificatestest.Request(pod, "test.liken.sh/client")
	if _, err := x509.ParseCertificateRequest(request.Spec.StubPKCS10Request); err != nil {
		t.Errorf("the request's CSR does not parse: %v", err)
	}
	if request.Spec.PodUID != pod.UID || string(request.Spec.NodeName) != pod.Spec.NodeName || request.Name != "player-0-client" {
		t.Errorf("the request %s names %s on %s, want the pod's uid %s on %s", request.Name, request.Spec.PodUID,
			request.Spec.NodeName, pod.UID, pod.Spec.NodeName)
	}
}

// fatalTB records the message of a Fatalf, and ends the goroutine of
// the fixture as testing.T does. Its TempDir is a directory that does
// not exist, so a write into it fails.
type fatalTB struct {
	testing.TB
	message string
}

func (f *fatalTB) Helper()         {}
func (f *fatalTB) TempDir() string { return "/nonexistent/podcertificatestest" }
func (f *fatalTB) Fatalf(format string, values ...any) {
	f.message = fmt.Sprintf(format, values...)
	runtime.Goexit()
}

// fatal runs the fixture with a fatalTB, and answers its message.
func fatal(t *testing.T, fixture func(testing.TB)) string {
	recorder := &fatalTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture(recorder)
	}()
	<-done
	return recorder.message
}

// A fixture that cannot make what the test asked for stops the test
// with the cause.
func TestAFixtureStopsTheTestWithTheCause(t *testing.T) {
	ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
	cases := []struct {
		name    string
		fixture func(testing.TB)
		want    string
	}{
		{"a key type that MintCA does not make", func(tb testing.TB) { podcertificatestest.NewCA(tb, "RSA3072") }, "minting the RSA3072 CA"},
		{"a leaf whose URI does not parse", func(tb testing.TB) { ca.Credentials(tb, podcertificates.Leaf{URI: "%zz"}) }, "signing the leaf"},
		{"a directory that does not exist", func(tb testing.TB) { ca.WriteTrust(tb) }, "writing /nonexistent/podcertificatestest/ca.pem"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := fatal(t, c.fixture); !strings.Contains(got, c.want) {
				t.Errorf("the fixture stopped with %q, want %q", got, c.want)
			}
		})
	}
}
