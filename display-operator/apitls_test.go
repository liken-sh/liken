package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// apiOnPipe is display-api on a pipe listener, with its own CA, a media
// CA whose client leaves it trusts, and the metrics of its handshakes.
type apiOnPipe struct {
	pipe     *pipeListener
	display  *podcertificatestest.CA
	media    *podcertificatestest.CA
	cluster  *testCluster
	readings *apiMetrics
}

func startAPIOnPipe(t *testing.T, settings podtls.Settings) *apiOnPipe {
	t.Helper()
	a := &apiOnPipe{
		pipe:     newPipeListener(t),
		display:  podcertificatestest.NewCA(t, podcertificates.MLDSA87),
		media:    podcertificatestest.NewCA(t, podcertificates.ECDSAP384),
		cluster:  newTestCluster(t),
		readings: newAPIMetrics(apiComponent, version),
	}
	identity := testIdentity(t, a.display)
	authorities := callerAuthorities{cluster: &clientAnchors{}, signers: []signerTrust{
		{domain: signerDomain, certificates: identity.trustedCertificates},
		{domain: mediaSignerDomain, certificates: func() []*x509.Certificate { return a.media.Trusted }},
	}}
	server := newTestAPI(t, a.cluster, newPipedSidecar(t))
	server.authorities = authorities
	a.pipe.serve(t, apiServerTLS(settings, identity, authorities), a.readings.handshakes().observer(apiListener), server)
	return a
}

// client trusts the API's leaf, presents the certificates given, and
// offers the groups given, or Go's own when there are none.
func (a *apiOnPipe) client(groups []tls.CurveID, offered ...tls.Certificate) *http.Client {
	return a.pipe.client(&tls.Config{RootCAs: a.display.Pool(), ServerName: "localhost",
		Certificates: offered, CurvePreferences: groups})
}

// leaf is the client leaf that a signer's CA issues to a pod.
func leafOf(t *testing.T, ca *podcertificatestest.CA, leaf podcertificates.Leaf) tls.Certificate {
	t.Helper()
	bundle := ca.Credentials(t, leaf)
	certificate, err := tls.X509KeyPair(bundle, bundle)
	if err != nil {
		t.Fatalf("reading the credential bundle: %v", err)
	}
	return certificate
}

func get(t *testing.T, client *http.Client, header http.Header) (*http.Response, error) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, "https://display-api"+apiRoot+"/displays/HDMI-A-1/screen.png", nil)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	if header != nil {
		request.Header = header
	}
	resp, err := client.Do(request)
	if err == nil {
		_ = resp.Body.Close()
	}
	return resp, err
}

func TestTheAPINegotiatesTLS13AndAHybridGroup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startAPIOnPipe(t, podtls.DefaultSettings())

		resp, err := get(t, api.client(nil), bearer("Bearer a-caller-token"))

		if err != nil {
			t.Fatalf("a client of Go's defaults: %v", err)
		}
		if resp.TLS.Version != tls.VersionTLS13 {
			t.Errorf("the handshake negotiated version %#x, want TLS 1.3", resp.TLS.Version)
		}
		if resp.TLS.CurveID != tls.X25519MLKEM768 {
			t.Errorf("the handshake negotiated %s, want X25519MLKEM768", podtls.GroupName(resp.TLS.CurveID))
		}
		scrape := scrapeHandler(t, processHandler(api.readings.registry, nil))
		if want := `display_tls_handshakes_total{group="X25519MLKEM768",listener="api"} 1`; !strings.Contains(scrape, want) {
			t.Errorf("the scrape has no line %s", want)
		}
	})
}

// A client with only a classical group fails against the default, and
// connects after the owner's setting adds its group.
func TestAClassicalClientConnectsOnlyAfterTheSettingAddsItsGroup(t *testing.T) {
	cases := []struct {
		name    string
		groups  string
		connect bool
	}{
		{"the default", "", false},
		{"x25519 added", "X25519MLKEM768,x25519", true},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				settings, err := podtls.ReadSettings(func(name string) string {
					if name == podtls.KeyExchangeGroupsVariable {
						return row.groups
					}
					return ""
				})
				if err != nil {
					t.Fatalf("reading the settings: %v", err)
				}
				api := startAPIOnPipe(t, settings)

				_, err = get(t, api.client([]tls.CurveID{tls.X25519}), bearer("Bearer a-caller-token"))
				synctest.Wait()

				if (err == nil) != row.connect {
					t.Errorf("the classical client connected: %v, want %t", err, row.connect)
				}
				failures := `display_tls_handshake_failures_total{listener="api"} 1`
				if scrape := scrapeHandler(t, processHandler(api.readings.registry, nil)); strings.Contains(scrape, failures) == row.connect {
					t.Errorf("the scrape has the line %s: %t, want %t", failures, !row.connect, !row.connect)
				}
			})
		})
	}
}

// The API maps a leaf of each CA to the user and groups that the
// SubjectAccessReview names. A pod leaf names the ServiceAccount in its
// URI SAN, with the groups that a TokenReview gives its token.
func TestTheAPIMapsALeafOfEachSignerToItsServiceAccount(t *testing.T) {
	cases := []struct {
		name   string
		ca     func(*apiOnPipe) *podcertificatestest.CA
		leaf   podcertificates.Leaf
		user   string
		groups []string
	}{
		{
			name: "a client leaf of the display signer",
			ca:   func(a *apiOnPipe) *podcertificatestest.CA { return a.display },
			leaf: podcertificates.ServiceAccountLeaf(signerDomain, "kiosk", "viewer"),
			user: "system:serviceaccount:kiosk:viewer",
			groups: []string{"system:serviceaccounts", "system:serviceaccounts:kiosk",
				"system:authenticated"},
		},
		{
			name: "media-api's leaf of the media signer",
			ca:   func(a *apiOnPipe) *podcertificatestest.CA { return a.media },
			leaf: podcertificates.ServiceAccountLeaf(mediaSignerDomain, "liken-system", "media-api", "media-api"),
			user: "system:serviceaccount:liken-system:media-api",
			groups: []string{"system:serviceaccounts", "system:serviceaccounts:liken-system",
				"system:authenticated"},
		},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api := startAPIOnPipe(t, podtls.DefaultSettings())

				resp, err := get(t, api.client(nil, leafOf(t, row.ca(api), row.leaf)), http.Header{})

				if err != nil {
					t.Fatalf("the request: %v", err)
				}
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("the request responded with %d, want 200", resp.StatusCode)
				}
				review := api.cluster.reviewed()[0].Spec
				if review.User != row.user || strings.Join(review.Groups, ",") != strings.Join(row.groups, ",") {
					t.Errorf("the review named %s in %v, want %s in %v", review.User, review.Groups, row.user, row.groups)
				}
			})
		})
	}
}

// A leaf of one signer that names another domain identifies no one, so
// a certificate of one CA is never read as another kind, and the
// request needs a token.
func TestALeafThatNamesAnotherDomainIsNotACaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startAPIOnPipe(t, podtls.DefaultSettings())
		posing := leafOf(t, api.media, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system", "display-capture"))

		resp, err := get(t, api.client(nil, posing), http.Header{})

		if err != nil {
			t.Fatalf("the request: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("the request responded with %d, want 401", resp.StatusCode)
		}
	})
}
