//go:build !pod

package main

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

func TestTheSignerCountsEachAnswerAndTheCA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := signOne(t, true, "node-a", catalogAnnotations(), func(fake *gossipFake, pod *Pod) {
			fake.requests[testLibraryNamespace+"/request-2"] = certificateRequest(t, "request-2", pod, "node-b", catalogAnnotations())
		})
		m := f.operator.metrics

		if got := testutil.ToFloat64(m.gossipRequests.WithLabelValues(outcomeIssued, "")); got != 1 {
			t.Errorf("issued = %v, want 1", got)
		}
		if got := testutil.ToFloat64(m.gossipRequests.WithLabelValues(outcomeDenied, podcertificates.DenyWrongNode)); got != 1 {
			t.Errorf("denied = %v, want 1", got)
		}
		if got := testutil.ToFloat64(m.gossipCAStep.WithLabelValues(podcertificates.StepSteady)); got != 1 {
			t.Errorf("step Steady = %v, want 1", got)
		}
		if got := testutil.ToFloat64(m.gossipCANotAfter); got == 0 {
			t.Error("the CA's notAfter is not reported")
		}
	})
}

func TestTheFirstListOfTheRequestsWakesThePassOnce(t *testing.T) {
	passWake := make(chan struct{}, 1)
	signer := &gossipSigner{passWake: passWake}
	signer.markServed()
	<-passWake
	signer.markServed()
	select {
	case <-passWake:
		t.Error("a second list woke the pass")
	default:
	}
	if !signer.served() || !signer.listed() {
		t.Error("the signer does not report the requests served")
	}
}

// A cluster that answers that it does not serve the requests is listed
// and not served, so each Catalog reports CertificatesUnavailable. The
// first answer wakes the pass.
func TestAClusterThatServesNoRequestsWakesThePassOnce(t *testing.T) {
	passWake := make(chan struct{}, 1)
	signer := &gossipSigner{passWake: passWake}
	signer.markUnserved()
	<-passWake
	signer.markUnserved()
	select {
	case <-passWake:
		t.Error("a second answer woke the pass")
	default:
	}
	if signer.served() || !signer.listed() {
		t.Errorf("served %v and listed %v, want listed alone", signer.served(), signer.listed())
	}
}

func TestTheSignerSignsNothingFromACASecretItCannotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := signOne(t, true, "node-a", catalogAnnotations(), func(fake *gossipFake, _ *Pod) {
			fake.secret = &corev1.Secret{Data: map[string][]byte{"issuing.crt": []byte("x"), "issuing.key": []byte("x")}}
		})

		if kind, _ := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); kind != "" {
			t.Errorf("condition = %q, want the request left pending", kind)
		}
		if log := f.log.String(); !strings.Contains(log, gossipCASecret) {
			t.Errorf("log = %q, want a line that names the Secret", log)
		}
	})
}
