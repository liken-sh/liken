package main

// These tests make real TLS handshakes with the API's public listener,
// over in-memory pipes, so they run in a synctest bubble.

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// apiListener is the API's public listener with the settings of a test.
type apiListener struct {
	base  string
	roots *x509.CertPool
	pipes *pipeListener
	t     *testing.T
}

// listen serves the harness's API with apiTLSConfig and podtls.Listen,
// as serveAPI does.
func (h *apiHarness) listen(t *testing.T, settings podtls.Settings) *apiListener {
	t.Helper()
	pipes := newPipeListener()
	listener := podtls.Listen(pipes, apiTLSConfig(settings, h.identity, h.server.trust),
		h.server.readings.handshakes(listenerAPI))
	serving := &http.Server{Handler: h.server, ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = serving.Serve(listener)
	}()
	t.Cleanup(func() {
		_ = serving.Close()
		<-done
	})
	return &apiListener{base: "https://audio-api.liken-system.svc", roots: h.ca.Pool(), pipes: pipes, t: t}
}

// caller is a client that trusts the signer's CAs, offers Go's default
// key exchange groups, and presents offered.
func (l *apiListener) caller(offered ...tls.Certificate) *http.Client {
	return l.callerWithGroups(nil, offered...)
}

func (l *apiListener) callerWithGroups(groups []tls.CurveID, offered ...tls.Certificate) *http.Client {
	transport := &http.Transport{
		DialContext:       l.pipes.dial,
		ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{
			RootCAs:          l.roots,
			Certificates:     offered,
			CurvePreferences: groups,
		},
	}
	l.t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

func get(t *testing.T, client *http.Client, target string) (*http.Response, error) {
	t.Helper()
	answer, err := client.Get(target)
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, answer.Body)
	_ = answer.Body.Close()
	return answer, nil
}

// scrapeHandler returns the body of a /metrics response without a
// network socket.
func scrapeHandler(t *testing.T, handler http.Handler) string {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	body, err := io.ReadAll(recorder.Result().Body)
	if err != nil {
		t.Fatalf("reading the scrape: %v", err)
	}
	return string(body)
}

func TestTheAPINegotiatesTLS13AndTheHybridGroupByDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newAPIHarness(t)
		harness.addSink("kitchen", "node-1", drillPipeWireNode)
		listener := harness.listen(t, podtls.DefaultSettings())

		answer, err := get(t, listener.caller(), listener.base+tapRoute)
		if err != nil {
			t.Fatalf("calling the API: %v", err)
		}
		if answer.TLS.Version != tls.VersionTLS13 || answer.TLS.CurveID != tls.X25519MLKEM768 {
			t.Errorf("the handshake negotiated version %x and group %s, want TLS 1.3 and X25519MLKEM768",
				answer.TLS.Version, podtls.GroupName(answer.TLS.CurveID))
		}
		// The server counts a handshake after the client has its answer.
		synctest.Wait()
		scraped := scrapeHandler(t, apiRegistryHandler(harness.server.readings, func() bool { return true }))
		if want := `audio_tls_handshakes_total{group="X25519MLKEM768",listener="api"} 1`; !strings.Contains(scraped, want) {
			t.Errorf("the scrape carries no %q:\n%s", want, scraped)
		}
	})
}

// A client with only a classical group fails against the default
// settings, and connects once the owner adds that group.
func TestAClassicalClientConnectsOnlyWhenTheSettingNamesItsGroup(t *testing.T) {
	cases := []struct {
		name     string
		groups   string
		connects bool
		counted  string
	}{
		{"the default", "", false, `audio_tls_handshake_failures_total{listener="api"} 1`},
		{"x25519 added", "X25519MLKEM768,x25519", true, `audio_tls_handshakes_total{group="x25519",listener="api"} 1`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				settings, err := podtls.ReadSettings(func(name string) string {
					if name == podtls.KeyExchangeGroupsVariable {
						return c.groups
					}
					return ""
				})
				if err != nil {
					t.Fatalf("reading the settings: %v", err)
				}
				harness := newAPIHarness(t)
				harness.addSink("kitchen", "node-1", drillPipeWireNode)
				listener := harness.listen(t, settings)

				_, err = get(t, listener.callerWithGroups([]tls.CurveID{tls.X25519}), listener.base+tapRoute)
				if connected := err == nil; connected != c.connects {
					t.Errorf("a client with only x25519 connected: %v (%v), want %v", connected, err, c.connects)
				}
				// The server counts a handshake after the client has its answer.
				synctest.Wait()
				scraped := scrapeHandler(t, apiRegistryHandler(harness.server.readings, func() bool { return true }))
				if !strings.Contains(scraped, c.counted) {
					t.Errorf("the scrape carries no %q:\n%s", c.counted, scraped)
				}
			})
		})
	}
}

// A client leaf of the API's own signer and one of media-operator's
// signer each name their ServiceAccount, with the user and groups that a
// TokenReview gives its token.
func TestALeafOfEachSignerIsItsServiceAccount(t *testing.T) {
	cases := []struct {
		name      string
		domain    string
		signer    func(*testing.T, *apiHarness) *podcertificatestest.CA
		namespace string
		account   string
	}{
		{"the audio signer", "audio.liken.sh", ownSigner, "default", "listener"},
		{"the media signer", "media.liken.sh", mediaSigner, "liken-system", "media-api"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				harness := newAPIHarness(t)
				harness.addSink("kitchen", "node-1", drillPipeWireNode)
				leaf := clientLeaf(t, c.signer(t, harness), podcertificates.ServiceAccountLeaf(c.domain, c.namespace, c.account))
				listener := harness.listen(t, podtls.DefaultSettings())

				answer, err := get(t, listener.caller(leaf), listener.base+tapRoute)
				if err != nil {
					t.Fatalf("calling the API: %v", err)
				}
				if answer.StatusCode != http.StatusOK {
					t.Fatalf("the call returned %s, want 200 OK", answer.Status)
				}
				review := harness.cluster.reviewed()[0].Spec
				wantUser := "system:serviceaccount:" + c.namespace + ":" + c.account
				wantGroups := "system:serviceaccounts,system:serviceaccounts:" + c.namespace + ",system:authenticated"
				if review.User != wantUser || strings.Join(review.Groups, ",") != wantGroups {
					t.Errorf("the review named %q in %v, want %q in [%s]", review.User, review.Groups, wantUser, wantGroups)
				}
				if reviews := harness.server.review.reviews(); reviews != 0 {
					t.Errorf("the API sent %d TokenReviews, want 0", reviews)
				}
			})
		})
	}
}

// A leaf is read in the form of the CA that verified it, so a media
// leaf that names the audio domain names nobody, through the whole
// listener. apicallers_test.go has each form of leaf.
func TestALeafNamesOnlyWhatItsOwnCAMayName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		harness := newAPIHarness(t)
		harness.addSink("kitchen", "node-1", drillPipeWireNode)
		posing := clientLeaf(t, mediaSigner(t, harness), podcertificates.ServiceAccountLeaf("audio.liken.sh", "liken-system", "audio-api"))
		listener := harness.listen(t, podtls.DefaultSettings())

		answer, err := get(t, listener.caller(posing), listener.base+tapRoute)
		if err != nil {
			t.Fatalf("calling the API: %v", err)
		}
		if answer.StatusCode != http.StatusUnauthorized {
			t.Errorf("a media leaf that names the audio domain returned %s, want 401 Unauthorized", answer.Status)
		}
	})
}

// ownSigner is the CA of the API's own signer.
func ownSigner(_ *testing.T, h *apiHarness) *podcertificatestest.CA { return h.ca }

// mediaSigner is a CA of media-operator's signer, which the API trusts.
func mediaSigner(t *testing.T, h *apiHarness) *podcertificatestest.CA {
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	h.media = ca.Trusted
	return ca
}

func clientLeaf(t *testing.T, ca *podcertificatestest.CA, leaf podcertificates.Leaf) tls.Certificate {
	t.Helper()
	pair, err := ca.Identity(leaf, time.Hour, time.Now())
	if err != nil {
		t.Fatalf("signing the client leaf: %v", err)
	}
	return pair
}
