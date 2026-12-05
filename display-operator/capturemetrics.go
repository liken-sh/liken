package main

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// These are the values of the reason label of
// display_capture_failures_total. denied is a capture that weston
// refused, busy is an output that already runs its limit of captures,
// compositor is any other compositor error, such as a missing socket
// or a lost connection, and encoder is an ffmpeg failure. The label
// never holds error text, so the number of series stays fixed and an
// alert can match each reason.
const (
	deniedReason     = "denied"
	busyReason       = "busy"
	compositorReason = "compositor"
	encoderReason    = "encoder"
)

// captureMetrics holds the metrics of the capture sidecar, which takes
// frames from the compositor on its node and encodes them.
type captureMetrics struct {
	registry  *prometheus.Registry
	readiness prometheus.GaugeFunc
	tls       *handshakeMetrics
	graph     *prometheus.GaugeVec
	bytes     *prometheus.CounterVec
	seconds   *prometheus.CounterVec
	active    *prometheus.GaugeVec
	frames    *prometheus.CounterVec
	failures  *prometheus.CounterVec
}

// newCaptureMetrics registers the metrics. ready reports whether the
// capture server can read its leaf, and the readiness gauge calls it at
// each scrape.
func newCaptureMetrics(component, version string, ready func() bool) *captureMetrics {
	registry := newProcessRegistry(component, version)
	m := &captureMetrics{
		registry: registry,
		readiness: prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "display_capture_ready",
			Help: "1 while the capture server can read the leaf that the kubelet wrote for it, 0 while it cannot.",
		}, func() float64 {
			if ready() {
				return 1
			}
			return 0
		}),
		tls: newHandshakeMetrics(registry, captureListener),
		graph: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "display_capture_conversion",
			Help: "1 on the graph this node converts frames with, 0 on the other.",
		}, []string{"graph"}),
		bytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_capture_bytes_total",
			Help: "Bytes this capture server encoded and sent, by aspect and format.",
		}, []string{"aspect", "format"}),
		seconds: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_capture_seconds_total",
			Help: "Seconds this capture server spent streaming, by aspect and format.",
		}, []string{"aspect", "format"}),
		active: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "display_captures_active",
			Help: "Captures running on this node right now.",
		}, []string{"aspect"}),
		frames: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_capture_frames_total",
			Help: "Frames this capture server received from the compositor, by format.",
		}, []string{"format"}),
		failures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "display_capture_failures_total",
			Help: "Captures that failed, by reason.",
		}, []string{"reason"}),
	}
	registry.MustRegister(m.readiness, m.graph, m.bytes, m.seconds, m.active, m.frames, m.failures)

	// rate() and increase() cannot count the first value of a series
	// that appears above zero, so an alert would miss the first
	// failures. So every series this process can write starts at 0.
	m.active.WithLabelValues(screenAspect).Set(0)
	m.graph.WithLabelValues(vaapiGraph).Set(0)
	m.graph.WithLabelValues(softwareGraph).Set(0)
	for _, reason := range []string{deniedReason, busyReason, compositorReason, encoderReason} {
		m.failures.WithLabelValues(reason).Add(0)
	}
	for _, form := range screenForms {
		m.bytes.WithLabelValues(screenAspect, form.mediaType).Add(0)
		m.seconds.WithLabelValues(screenAspect, form.mediaType).Add(0)
		m.frames.WithLabelValues(form.mediaType).Add(0)
	}
	return m
}

// handshakes counts the handshakes of the capture listener.
func (m *captureMetrics) handshakes() *handshakeMetrics {
	if m == nil {
		return nil
	}
	return m.tls
}

// converting sets the gauge of the ffmpeg graph the node uses to 1
// and the other to 0, so a dashboard can count the nodes that fell
// back to software conversion.
func (m *captureMetrics) converting(software bool) {
	if m == nil {
		return
	}
	chosen, other := vaapiGraph, softwareGraph
	if software {
		chosen, other = softwareGraph, vaapiGraph
	}
	m.graph.WithLabelValues(chosen).Set(1)
	m.graph.WithLabelValues(other).Set(0)
}

func (m *captureMetrics) wrote(aspect, format string, count int) {
	if m == nil {
		return
	}
	m.bytes.WithLabelValues(aspect, format).Add(float64(count))
}

func (m *captureMetrics) streamed(aspect, format string, over time.Duration) {
	if m == nil {
		return
	}
	m.seconds.WithLabelValues(aspect, format).Add(over.Seconds())
}

func (m *captureMetrics) capturing(aspect string, delta float64) {
	if m == nil {
		return
	}
	m.active.WithLabelValues(aspect).Add(delta)
}

func (m *captureMetrics) framed(format string) {
	if m == nil {
		return
	}
	m.frames.WithLabelValues(format).Inc()
}

// failed counts one failed capture. reason is one of the reason
// constants above.
func (m *captureMetrics) failed(reason string) {
	if m == nil {
		return
	}
	m.failures.WithLabelValues(reason).Inc()
}
