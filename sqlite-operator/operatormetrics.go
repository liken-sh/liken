package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// metricsAddress is the variable with the host:port of /metrics, for the
// agent and for the operator. When it is empty, the process serves none. The
// port is plain HTTP, so a metric has names and counts, and never a key or a
// value of a row.
const metricsAddress = "SQLITE_METRICS_ADDRESS"

func listenForMetrics(address string) (net.Listener, error) {
	if address == "" {
		return nil, nil
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listening for the metrics at %s of %s: %w", address, metricsAddress, err)
	}
	return listener, nil
}

// newRegistry has what every process of this program reports.
func newRegistry() *prometheus.Registry {
	r := prometheus.NewRegistry()
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "liken_build_info", Help: "The release the process was built from, value 1."}, []string{"component", "version"})
	info.WithLabelValues(component, version()).Set(1)
	r.MustRegister(info, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return r
}

func serveMetrics(ctx context.Context, listener net.Listener, registry *prometheus.Registry) error {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	return serveHTTP(ctx, listener, mux)
}

// operatorMetrics counts the work of the operator. The agents have the
// metrics of the copies.
type operatorMetrics struct {
	registry *prometheus.Registry
	took     prometheus.Observer
	failed   prometheus.Counter
	reopened *prometheus.CounterVec
}

func newOperatorMetrics() *operatorMetrics {
	m := &operatorMetrics{
		registry: newRegistry(),
	}
	took := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "sqlite_reconcile_duration_seconds",
		Help: "How long one pass over all Databases takes.", Buckets: prometheus.ExponentialBuckets(0.001, 4, 8)}, []string{"kind"})
	failed := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "sqlite_reconcile_errors_total",
		Help: "Passes in which at least one Database failed."}, []string{"kind"})
	m.reopened = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "sqlite_watch_restarts_total",
		Help: "Watches that closed and opened again, by the plural name of the resource."}, []string{"kind"})
	m.registry.MustRegister(took, failed, m.reopened)
	m.took, m.failed = took.WithLabelValues("Database"), failed.WithLabelValues("Database")
	return m
}

func (m *operatorMetrics) pass(began time.Time, err error) {
	m.took.Observe(time.Since(began).Seconds())
	if err != nil {
		m.failed.Inc()
	}
}
