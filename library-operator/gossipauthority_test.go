//go:build !pod

package main

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
)

func TestTheSignerCountsEachAnswerAndTheCA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		authority.metrics = newMetrics("test")
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
		fake.requests[testLibraryNamespace+"/request-2"] = certificateRequest(t, "request-2", pod, "node-b", catalogAnnotations())

		authority.round(t.Context(), time.Now())

		if got := testutil.ToFloat64(authority.metrics.gossipRequests.WithLabelValues(outcomeIssued, "")); got != 1 {
			t.Errorf("issued = %v, want 1", got)
		}
		if got := testutil.ToFloat64(authority.metrics.gossipRequests.WithLabelValues(outcomeDenied, denyWrongNode)); got != 1 {
			t.Errorf("denied = %v, want 1", got)
		}
		if got := testutil.ToFloat64(authority.metrics.gossipCAStep.WithLabelValues(caSteady)); got != 1 {
			t.Errorf("step Steady = %v, want 1", got)
		}
		if got := testutil.ToFloat64(authority.metrics.gossipCANotAfter); got == 0 {
			t.Error("the CA's notAfter is not reported")
		}
	})
}

func TestARequestDeletedBeforeItsAnswerIsForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
		fake.statusFaults = []gossipFault{{http.StatusNotFound, "gone"}}

		if due := authority.round(t.Context(), time.Now()); !due.IsZero() && due.Before(time.Now().Add(time.Hour)) {
			t.Errorf("the next try is at %s, want none", due)
		}
		if len(authority.retries) != 0 {
			t.Errorf("retries = %v, want none", authority.retries)
		}
	})
}

func TestTheSignerSignsNothingFromACASecretItCannotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		fake.secret = &corev1.Secret{Data: map[string][]byte{caIssuingCertKey: []byte("x"), caIssuingKeyKey: []byte("x")}}
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
		var log strings.Builder
		authority.log = &log

		authority.round(t.Context(), time.Now())

		if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != "" {
			t.Errorf("condition = %q, want the request left pending", kind)
		}
		if !strings.Contains(log.String(), gossipCASecret) {
			t.Errorf("log = %q, want a line that names the Secret", log.String())
		}
	})
}

func TestTheFirstListOfTheRequestsWakesThePassOnce(t *testing.T) {
	passWake := make(chan struct{}, 1)
	authority := newGossipAuthority(nil, nil, nil, defaultGossipSettings(), testOperatorNamespace, passWake)
	authority.markServed()
	<-passWake
	authority.markServed()
	select {
	case <-passWake:
		t.Error("a second list woke the pass")
	default:
	}
	if !authority.served() {
		t.Error("the authority does not report the requests served")
	}
}

func TestTheOperatorMintsNoCAOfAnUnknownKeyType(t *testing.T) {
	if _, err := mintCA("RSA4096", time.Hour, time.Now()); err == nil {
		t.Error("minted a CA of an unknown key type")
	}
}

func TestTheNextWakeOfTheCAIsItsNextDeadline(t *testing.T) {
	settings := defaultGossipSettings()
	now := time.Now()
	issuing, err := mintCA(caKeyECDSAP384, settings.caLifetime, now)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		state caState
		want  time.Time
	}{
		{"steady", caState{step: caSteady, issuing: issuing}, renewAt(issuing.cert)},
		{"publishing", caState{step: caPublishing, publishedAt: now}, now.Add(settings.bundlePropagation)},
		{"retiring", caState{step: caRetiring, retireAt: now}, now},
		{"empty", caState{step: caSteady}, time.Time{}},
	}
	for _, test := range tests {
		if got := nextCAWake(test.state, settings); !got.Equal(test.want) {
			t.Errorf("%s: wake = %s, want %s", test.name, got, test.want)
		}
	}
}
