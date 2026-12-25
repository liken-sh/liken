package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// metricsText reads a registry as a scrape does.
func metricsText(r *prometheus.Registry) string {
	w := httptest.NewRecorder()
	promhttp.HandlerFor(r, promhttp.HandlerOpts{}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return w.Body.String()
}

func wantMetrics(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(text, line) {
			t.Errorf("the metrics have no %s", line)
		}
	}
}

func TestTheMetricsOfTheOperator(t *testing.T) {
	// An alert on the first failure needs the zero before it.
	wantMetrics(t, metricsText(newOperatorMetrics().registry), `sqlite_reconcile_errors_total{kind="Database"} 0`, `liken_build_info{component="sqlite-operator"`)
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example())
		text := metricsText(a.metrics.registry)
		wantMetrics(t, text, `sqlite_reconcile_errors_total{kind="Database"} 0`, `sqlite_watch_restarts_total{kind="databases"} 0`)
		equal(t, strings.Contains(text, `sqlite_reconcile_duration_seconds_count{kind="Database"} 0`), false)
	})
	m := newOperatorMetrics()
	m.pass(time.Now(), io.ErrUnexpectedEOF)
	wantMetrics(t, metricsText(m.registry), `sqlite_reconcile_errors_total{kind="Database"} 1`)
}

func TestTheAddressOfTheMetrics(t *testing.T) {
	none, err := listenForMetrics("")
	check(t, err)
	equal(t, none == nil, true)
	_, err = listenForMetrics("9200")
	equal(t, err != nil && strings.Contains(err.Error(), metricsAddress), true)
}
