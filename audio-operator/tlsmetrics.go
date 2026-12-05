package main

// Both listeners with TLS count their handshakes: the API's public
// listener, with the listener label api, and each capture pod's
// listener, with capture. The group label is the key exchange group
// that a handshake negotiated, by its name in the IANA TLS Supported
// Groups registry, so a dashboard shows whether any client still uses
// a classical group. A client that offers no group of the settings
// fails its handshake, and counts in the failures.

import (
	"crypto/tls"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// The values of the listener label.
const (
	listenerAPI     = "api"
	listenerCapture = "capture"
)

type handshakeMetrics struct {
	completed *prometheus.CounterVec
	failed    *prometheus.CounterVec
}

func newHandshakeMetrics() handshakeMetrics {
	return handshakeMetrics{
		completed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "audio_tls_handshakes_total",
			Help: "TLS handshakes that completed, by listener and by the negotiated key exchange group.",
		}, []string{"listener", "group"}),
		failed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "audio_tls_handshake_failures_total",
			Help: "TLS handshakes that did not complete, by listener.",
		}, []string{"listener"}),
	}
}

func (m handshakeMetrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{m.completed, m.failed}
}

// observer counts the handshakes of one listener.
func (m handshakeMetrics) observer(listener string) podtls.Observer {
	return podtls.Observer{
		Handshake: func(state tls.ConnectionState) {
			m.completed.WithLabelValues(listener, podtls.GroupName(state.CurveID)).Inc()
		},
		Failed: func(error) { m.failed.WithLabelValues(listener).Inc() },
	}
}
