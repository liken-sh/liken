package main

import (
	"crypto/tls"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// handshakeWith dials the listener with a client that trusts the media
// CA and offers only the groups, or Go's default groups when it names
// none, and answers the connection state or the error.
func handshakeWith(t *testing.T, dial dialFunc, fixture *apiFixture, groups ...tls.CurveID) (tls.ConnectionState, error) {
	t.Helper()
	conn, err := dial(t.Context(), "tcp", "localhost:443")
	mustSucceed(t, err)
	client := tls.Client(conn, &tls.Config{RootCAs: fixture.media.Pool(), ServerName: "localhost", CurvePreferences: groups})
	t.Cleanup(func() { _ = client.Close() })
	err = client.HandshakeContext(t.Context())
	return client.ConnectionState(), err
}

func TestTheListenerNegotiatesTLS13AndAHybridGroup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)
		_, _, dial := listenOver(t, fixture)

		state, err := handshakeWith(t, dial, fixture)
		mustSucceed(t, err)
		synctest.Wait()

		mustMatch(t, state.Version, uint16(tls.VersionTLS13))
		mustMatch(t, state.CurveID, tls.X25519MLKEM768)
		mustMatch(t, testutil.ToFloat64(fixture.server.metrics.handshakes.WithLabelValues(apiListener, "X25519MLKEM768")), 1.0)
	})
}

// A client with no ML-KEM fails against the defaults, and succeeds once
// the owner's setting adds a classical group.
func TestAClassicalClientNeedsTheOwnersSetting(t *testing.T) {
	rows := []struct {
		name   string
		groups string
		works  bool
	}{
		{"the default groups", "", false},
		{"x25519 added", "X25519MLKEM768,x25519", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newAPIFixture(t)
				settings, err := podtls.ReadSettings(func(name string) string {
					if name == podtls.KeyExchangeGroupsVariable {
						return row.groups
					}
					return ""
				})
				mustSucceed(t, err)
				fixture.server.tls = settings
				_, _, dial := listenOver(t, fixture)

				_, err = handshakeWith(t, dial, fixture, tls.X25519)
				synctest.Wait()

				mustMatch(t, err == nil, row.works)
				failures := testutil.ToFloat64(fixture.server.metrics.handshakeFailures.WithLabelValues(apiListener))
				mustMatch(t, failures == 0, row.works)
			})
		})
	}
}

// A pod's leaf from the media signer is the pod's ServiceAccount, with
// the groups that a TokenReview of its token gives.
func TestAPodLeafIsItsServiceAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)
		base, anchor, dial := listenOver(t, fixture)
		viewer := podcertificates.ServiceAccountLeaf(mediaSignerDomain, "studio", "recorder")
		leaf, err := fixture.media.Identity(viewer, podcertificates.MinimumLeafLifetime, time.Now())
		mustSucceed(t, err)

		response, err := callerWith(dial, anchor, leaf).Get(base + playerPathFor(""))
		mustSucceed(t, err)
		mustSucceed(t, response.Body.Close())

		mustMatch(t, response.StatusCode, http.StatusOK)
		mustMatch(t, fixture.plane.tokenReviews, 0)
		review := fixture.plane.reviews[0].Spec
		mustMatch(t, review.User, "system:serviceaccount:studio:recorder")
		mustMatchAll(t, review.Groups, []string{"system:serviceaccounts", "system:serviceaccounts:studio", "system:authenticated"})
	})
}
