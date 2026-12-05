package main

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// siblingCall is what a sibling saw of one request.
type siblingCall struct {
	caller        string
	group         tls.CurveID
	authorization string
}

// servedSibling is display-api on a pipeListener: it serves a leaf of
// its own CA, and requires a client leaf of the media CA, as it does
// with its projection of the media signer.
type servedSibling struct {
	socket *pipeListener
	mutex  sync.Mutex
	calls  []siblingCall
}

func serveSibling(t *testing.T, display, media *podcertificatestest.CA) *servedSibling {
	t.Helper()
	served, err := display.Identity(podcertificates.ServiceAccountLeaf("display.liken.sh", defaultAPINamespace, "display-api",
		"display-api.liken-system.svc"), 168*time.Hour, time.Now())
	mustSucceed(t, err)
	sibling := &servedSibling{socket: newPipeListener()}
	config := podtls.DefaultSettings().ServerConfig(
		func() (*tls.Certificate, error) { return &served, nil },
		func() (*x509.CertPool, error) { return media.Pool(), nil },
		tls.RequireAndVerifyClientCert)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sibling.mutex.Lock()
			sibling.calls = append(sibling.calls, siblingCall{caller: r.TLS.PeerCertificates[0].URIs[0].String(),
				group: r.TLS.CurveID, authorization: r.Header.Get("Authorization")})
			sibling.mutex.Unlock()
		}),
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() { _ = server.Serve(podtls.Listen(sibling.socket, config, podtls.Observer{})) }()
	t.Cleanup(func() { _ = server.Close() })
	return sibling
}

func (s *servedSibling) seen() []siblingCall {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return append([]siblingCall(nil), s.calls...)
}

// siblingCAs are the media CA and the CAs of the two siblings.
type siblingCAs struct {
	media, display, audio *podcertificatestest.CA
}

func newSiblingCAs(t *testing.T) siblingCAs {
	t.Helper()
	return siblingCAs{
		media:   podcertificatestest.NewCA(t, podcertificates.MLDSA87),
		display: podcertificatestest.NewCA(t, podcertificates.MLDSA87),
		audio:   podcertificatestest.NewCA(t, podcertificates.MLDSA87),
	}
}

// callDisplay calls display-api from media-api, with the trust that
// bundle reads.
func callDisplay(t *testing.T, cas siblingCAs, sibling *servedSibling, bundle string) (*http.Response, error) {
	t.Helper()
	identity := signedIdentity(t, cas.media)
	client := siblingClient(podtls.DefaultSettings(), identity.certificate, podtls.TrustFiles(bundle), sibling.socket.dial)
	return client.Get(testDisplayBase + "/v1/display")
}

// media-api presents its own leaf to display-api, and display-api reads
// media-api's ServiceAccount from it. The request has no token, and the
// handshake negotiates a hybrid group.
func TestASiblingIsCalledWithTheLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cas := newSiblingCAs(t)
		sibling := serveSibling(t, cas.display, cas.media)

		response, err := callDisplay(t, cas, sibling, cas.display.WriteTrust(t))

		mustSucceed(t, err)
		drain(response.Body)
		mustMatchAll(t, sibling.seen(), []siblingCall{{
			caller: "spiffe://media.liken.sh/ns/liken-system/sa/media-api",
			group:  tls.X25519MLKEM768,
		}})
	})
}

// media-api checks a sibling's leaf against that sibling's bundle
// alone. With no bundle, as on a cluster with no display-operator, the
// call fails and media-api keeps running.
func TestASiblingIsRefusedWithoutItsOwnBundle(t *testing.T) {
	rows := []struct {
		name   string
		bundle func(t *testing.T, cas siblingCAs) string
	}{
		{"no bundle", func(t *testing.T, _ siblingCAs) string { return filepath.Join(t.TempDir(), "absent.pem") }},
		{"another sibling's bundle", func(t *testing.T, cas siblingCAs) string { return cas.audio.WriteTrust(t) }},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cas := newSiblingCAs(t)
				sibling := serveSibling(t, cas.display, cas.media)

				_, err := callDisplay(t, cas, sibling, row.bundle(t, cas))

				mustFail(t, err)
				mustMatch(t, len(sibling.seen()), 0)
			})
		})
	}
}

// Each sibling's client reads the file that deploy/api.yaml projects
// from that sibling's signer, so it reaches its own sibling and is
// refused by the other.
func TestEachSiblingHasAClientOfItsOwn(t *testing.T) {
	rows := []struct {
		name    string
		served  func(cas siblingCAs) *podcertificatestest.CA
		reaches string
		refused string
	}{
		{"display-api", func(cas siblingCAs) *podcertificatestest.CA { return cas.display }, upstreamDisplay, upstreamAudio},
		{"audio-api", func(cas siblingCAs) *podcertificatestest.CA { return cas.audio }, upstreamAudio, upstreamDisplay},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cas := newSiblingCAs(t)
				sibling := serveSibling(t, row.served(cas), cas.media)
				directory := t.TempDir()
				mustSucceed(t, os.WriteFile(filepath.Join(directory, "display-api.pem"), cas.display.Trust(), 0o600))
				mustSucceed(t, os.WriteFile(filepath.Join(directory, "audio-api.pem"), cas.audio.Trust(), 0o600))
				clients := siblingClients(podtls.DefaultSettings(), signedIdentity(t, cas.media).certificate,
					directory, sibling.socket.dial)

				response, err := clients[row.reaches].Get(testDisplayBase + "/v1/display")
				mustSucceed(t, err)
				drain(response.Body)
				_, err = clients[row.refused].Get(testDisplayBase + "/v1/display")
				mustFail(t, err)
				mustMatch(t, len(sibling.seen()), 1)
			})
		})
	}
}
