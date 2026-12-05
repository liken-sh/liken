package main

// Only the capture container exports these series, and the API
// container exports its own request metrics, so a tap is not counted
// twice.
//
// /metrics, /healthz, and /readyz are on the plain metrics port, because
// Prometheus and the kubelet have no client certificate for the capture
// port.

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// captureComponent is this process's name on liken_build_info.
const captureComponent = "audio-capture"

// Every call to failed passes one of these reasons, so the reason label
// of audio_capture_failures_total has a fixed set of values and the
// dashboard's panel by reason covers every failure.
const (
	failureConnect     = "connect"
	failureTarget      = "target"
	failureWrongTarget = "wrong-target"
	failureEncoder     = "encoder"
	failureLimit       = "limit"
	failureCertificate = "certificate"
)

// Each method of captureMetrics does nothing on a nil receiver.
// captureRegistryHandler needs a non-nil one.
type captureMetrics struct {
	registry *prometheus.Registry

	ready    prometheus.Gauge
	bytes    *prometheus.CounterVec
	seconds  *prometheus.CounterVec
	active   *prometheus.GaugeVec
	failures *prometheus.CounterVec
	tls      handshakeMetrics

	// readyNow is the value of ready, for /readyz.
	readyNow atomic.Bool
}

func newCaptureMetrics(version string) *captureMetrics {
	m := &captureMetrics{
		registry: prometheus.NewRegistry(),
		ready: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "audio_capture_ready",
			Help: "One while the capture pod can read its leaf and can serve a tap.",
		}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "audio_capture_bytes_total",
			Help: "Bytes this container has sent as capture bodies.",
		}, []string{"aspect", "format"}),
		seconds: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "audio_capture_seconds_total",
			Help: "Seconds this container has held capture streams open.",
		}, []string{"aspect", "format"}),
		active: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "audio_captures_active",
			Help: "Capture streams running on this node now.",
		}, []string{"aspect"}),
		failures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "audio_capture_failures_total",
			Help: "Taps that failed, by the kind of failure.",
		}, []string{"reason"}),
		tls: newHandshakeMetrics(),
	}

	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "liken_build_info",
		Help: "The release this process was built from. Always 1.",
	}, []string{"component", "version"})
	buildInfo.WithLabelValues(captureComponent, version).Set(1)

	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo,
		m.ready, m.bytes, m.seconds, m.active, m.failures,
	)
	m.registry.MustRegister(m.tls.collectors()...)
	return m
}

// readiness sets audio_capture_ready to 1 when the capture pod can read
// the leaf that the kubelet wrote, because without it no tap can
// complete a TLS handshake.
func (m *captureMetrics) readiness(hasCertificate bool) {
	if m == nil {
		return
	}
	m.readyNow.Store(hasCertificate)
	m.ready.Set(gauge(hasCertificate))
}

func (m *captureMetrics) isReady() bool {
	return m != nil && m.readyNow.Load()
}

// handshakes counts the handshakes of the capture listener.
func (m *captureMetrics) handshakes(listener string) podtls.Observer {
	return m.tls.observer(listener)
}

func (m *captureMetrics) started(aspect string) {
	if m == nil {
		return
	}
	m.active.WithLabelValues(aspect).Inc()
}

func (m *captureMetrics) finished(aspect, format string, sent int64, ran time.Duration) {
	if m == nil {
		return
	}
	m.active.WithLabelValues(aspect).Dec()
	m.bytes.WithLabelValues(aspect, format).Add(float64(sent))
	m.seconds.WithLabelValues(aspect, format).Add(ran.Seconds())
}

func (m *captureMetrics) failed(reason string) {
	if m == nil {
		return
	}
	m.failures.WithLabelValues(reason).Inc()
}

func captureRegistryHandler(m *captureMetrics) http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}
