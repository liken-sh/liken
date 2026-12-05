//go:build !pod

package main

// The signer's metrics (plan 104). A request's series names no pod and
// no namespace, because a refusal is rare and its Event names the pod.

import (
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// The steps of a CA rotation, each a value of the label step.
var caSteps = []string{podcertificates.StepSteady, podcertificates.StepPublishing, podcertificates.StepRetiring}

// The outcomes of a request.
const (
	outcomeIssued = "issued"
	outcomeDenied = "denied"
	outcomeFailed = "failed"
)

// countRequest counts one answered request.
func (m *metrics) countRequest(outcome, reason string) {
	if m == nil {
		return
	}
	m.gossipRequests.WithLabelValues(outcome, reason).Inc()
}

// observeCA records the CA that signs now and the step of the rotation.
func (m *metrics) observeCA(notAfter time.Time, step string) {
	if m == nil {
		return
	}
	m.gossipCANotAfter.Set(float64(notAfter.Unix()))
	for _, one := range caSteps {
		value := 0.0
		if one == step {
			value = 1
		}
		m.gossipCAStep.WithLabelValues(one).Set(value)
	}
}
