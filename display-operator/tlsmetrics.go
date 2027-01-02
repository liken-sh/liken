package main

// The counts of TLS handshakes on the listener of display-api, as root
// plan 96 asks: which key exchange group each
// handshake negotiated, and how many handshakes failed. A client that
// offers no group of TLS_KEY_EXCHANGE_GROUPS shows as a failure. Each
// hop between pods has its server here, so the clients count nothing.

import (
	"crypto/tls"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// apiListener is the value of the listener label. The capture server has
// the same counters with the value capture.
const apiListener = "api"

type handshakeMetrics struct {
	handshakes *prometheus.CounterVec
	failures   *prometheus.CounterVec
}

// newHandshakeMetrics registers the counters, and starts the failures of
// the listener at 0, so that an alert counts the first failure.
func newHandshakeMetrics(registry *prometheus.Registry, listener string) *handshakeMetrics {
	m := &handshakeMetrics{
		handshakes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_tls_handshakes_total",
			Help: "TLS handshakes that completed, by listener and by the key exchange group they negotiated.",
		}, []string{"listener", "group"}),
		failures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_tls_handshake_failures_total",
			Help: "TLS handshakes that failed, by listener.",
		}, []string{"listener"}),
	}
	registry.MustRegister(m.handshakes, m.failures)
	m.failures.WithLabelValues(listener).Add(0)
	return m
}

// observer counts the handshakes of one listener. A nil
// *handshakeMetrics counts nothing, so a test can listen without
// metrics.
func (m *handshakeMetrics) observer(listener string) podtls.Observer {
	if m == nil {
		return podtls.Observer{}
	}
	return podtls.Observer{
		Handshake: func(state tls.ConnectionState) {
			m.handshakes.WithLabelValues(listener, podtls.GroupName(state.CurveID)).Inc()
		},
		Failed: func(error) { m.failures.WithLabelValues(listener).Inc() },
	}
}
