package main

// The Prometheus metrics, with the names, the labels, and the port of
// root plan 65. A scrape reads only memory: it sends nothing to a mixer
// or to the API server.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// version is the release that this binary was built from. The Dockerfile
// sets it with -ldflags.
var version = "dev"

// metricsAddressVariable sets where /metrics listens, such as :9200. An
// empty value turns the listener off.
const metricsAddressVariable = "METRICS_ADDRESS"

type metrics struct {
	registry *prometheus.Registry

	reconcileDuration *prometheus.HistogramVec
	reconcileErrors   *prometheus.CounterVec
	watchRestarts     *prometheus.CounterVec
	states            *states
}

func newMetrics(release string) *metrics {
	m := &metrics{
		registry: prometheus.NewRegistry(),
		reconcileDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "studio_reconcile_duration_seconds",
			Help: "How long a pass took to bring the status of one object up to date.",
		}, []string{"kind"}),
		reconcileErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "studio_reconcile_errors_total",
			Help: "Status writes of one object that failed.",
		}, []string{"kind"}),
		watchRestarts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "studio_watch_restarts_total",
			Help: "Watches that the API server closed and the operator opened again.",
		}, []string{"kind"}),
		states: &states{},
	}
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "liken_build_info",
		Help: "The release this process was built from. Always 1.",
	}, []string{"component", "version"})
	buildInfo.WithLabelValues(component, release).Set(1)

	// Prometheus computes a rate from two samples, so a counter that
	// first appears at 1 hides that increment. Each one starts at 0.
	for _, kind := range []string{studio.StudioKind, studio.MixerKind} {
		m.reconcileDuration.WithLabelValues(kind)
		m.reconcileErrors.WithLabelValues(kind)
	}
	for _, kind := range watchedKinds {
		m.watchRestarts.WithLabelValues(kind)
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo, m.reconcileDuration, m.reconcileErrors, m.watchRestarts, m.states,
	)
	return m
}

// settled records how long one object took since start. An object whose
// status didn't change counts too.
func (m *metrics) settled(kind string, start time.Time, err error) {
	m.reconcileDuration.WithLabelValues(kind).Observe(time.Since(start).Seconds())
	if err != nil {
		m.reconcileErrors.WithLabelValues(kind).Inc()
	}
}

func (m *metrics) handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{}))
	return mux
}

// serve answers scrapes until ctx ends. A failure is logged and doesn't
// end the process, because the operator works without a scraper.
func (m *metrics) serve(ctx context.Context, listener net.Listener) {
	server := &http.Server{Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second}
	defer context.AfterFunc(ctx, func() { _ = server.Close() })()
	if err := server.Serve(listener); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "studio-operator: serving the metrics: %v\n", err)
	}
}

// states has the conditions of every object after the last pass. It is a
// collector of its own, so an object that is gone has no series, and a
// scrape during a pass sees the whole last one.
type states struct {
	mutex   sync.Mutex
	samples []prometheus.Metric
}

var (
	studioReadyGauge = prometheus.NewDesc("studio_ready",
		"One while the Studio is Ready, zero while it is not or the operator can't tell.", []string{"namespace", "studio"}, nil)
	instrumentsReadyGauge = prometheus.NewDesc("studio_instruments_ready",
		"One while the instruments of the Studio are ready, zero while they are not. A Studio without instruments has none.", []string{"namespace", "studio"}, nil)
	playbackReadyGauge = prometheus.NewDesc("studio_playback_ready",
		"One while the playback channels of the Studio are ready, zero while they are not or the operator can't tell. A Studio without playback has none.", []string{"namespace", "studio"}, nil)
	backingTracksReadyGauge = prometheus.NewDesc("studio_backing_tracks_ready",
		"One while the backing tracks of the Studio are ready, zero while they are not or the operator can't tell. A Studio without backing tracks has none.", []string{"namespace", "studio"}, nil)
	mixerReadyGauge = prometheus.NewDesc("studio_mixer_ready",
		"One while the Mixer is Ready, zero while it is not or the operator can't tell.", []string{"mixer"}, nil)
	mixerReachableGauge = prometheus.NewDesc("studio_mixer_reachable",
		"One while the mixer answers over the network, zero while it does not or the operator can't tell.", []string{"mixer"}, nil)
)

func (s *states) Describe(out chan<- *prometheus.Desc) {
	for _, gauge := range []*prometheus.Desc{studioReadyGauge, instrumentsReadyGauge, playbackReadyGauge, backingTracksReadyGauge, mixerReadyGauge, mixerReachableGauge} {
		out <- gauge
	}
}

func (s *states) Collect(out chan<- prometheus.Metric) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for _, sample := range s.samples {
		out <- sample
	}
}

// replace takes the conditions of every object that a pass has settled.
func (s *states) replace(mixers []studio.Mixer, studios []studio.Studio) {
	var samples []prometheus.Metric
	add := func(gauge *prometheus.Desc, held []conditions.Condition, kind string, labels ...string) {
		condition, found := conditions.Find(held, kind)
		if !found {
			return
		}
		value := 0.0
		if condition.Status == conditions.True {
			value = 1
		}
		samples = append(samples, prometheus.MustNewConstMetric(gauge, prometheus.GaugeValue, value, labels...))
	}
	for _, item := range mixers {
		add(mixerReadyGauge, item.Status.Conditions, conditionReady, item.Metadata.Name)
		add(mixerReachableGauge, item.Status.Conditions, conditionReachable, item.Metadata.Name)
	}
	for _, item := range studios {
		add(studioReadyGauge, item.Status.Conditions, conditionReady, item.Metadata.Namespace, item.Metadata.Name)
		add(instrumentsReadyGauge, item.Status.Conditions, studio.ConditionInstrumentsReady, item.Metadata.Namespace, item.Metadata.Name)
		add(playbackReadyGauge, item.Status.Conditions, studio.ConditionPlaybackReady, item.Metadata.Namespace, item.Metadata.Name)
		add(backingTracksReadyGauge, item.Status.Conditions, studio.ConditionBackingTracksReady, item.Metadata.Namespace, item.Metadata.Name)
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.samples = samples
}
