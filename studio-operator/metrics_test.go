package main

// These tests read the registry through its HTTP handler, as Prometheus
// does, and check deploy/monitoring against it.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func scrape(t *testing.T, m *metrics) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	m.handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("the scrape returned %d, want 200", recorder.Code)
	}
	return recorder.Body.String()
}

func expectSamples(t *testing.T, body string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains("\n"+body, "\n"+line+"\n") {
			t.Errorf("the scrape has no sample %q, want it", line)
		}
	}
}

func TestEveryCounterStartsAtZero(t *testing.T) {
	expectSamples(t, scrape(t, newMetrics("2026.12.26-001")),
		`liken_build_info{component="studio-operator",version="2026.12.26-001"} 1`,
		`studio_reconcile_errors_total{kind="Mixer"} 0`,
		`studio_reconcile_duration_seconds_count{kind="Studio"} 0`,
		`studio_watch_restarts_total{kind="MidiPort"} 0`,
	)
}

// withPlainTrack adds a playback, and a backing track that doesn't use it, to a
// Studio.
func withPlainTrack(s studio.Studio) studio.Studio {
	s.Spec.Playback = []studio.Playback{{Name: "computer", Mixer: "rack", Channels: []int{15, 16}}}
	s.Spec.BackingTracks = []studio.BackingTrack{{Name: "phone", Channels: []string{"kick"}}}
	return s
}

func TestAScrapeHasTheStateOfEachObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.connect(keysOut, synthIn, conditions.True)
		w.api.put(studio.StudiosPath, withPlainTrack(withSynth(practiceRoom())))
		w.run(t)
		expectSamples(t, scrape(t, w.metrics),
			`studio_mixer_reachable{mixer="rack"} 1`,
			`studio_mixer_ready{mixer="rack"} 1`,
			`studio_ready{namespace="music",studio="practice-room"} 1`,
			`studio_instruments_ready{namespace="music",studio="practice-room"} 1`,
			`studio_backing_tracks_ready{namespace="music",studio="practice-room"} 1`,
			`studio_playback_ready{namespace="music",studio="practice-room"} 0`,
		)

		w.plugIn(synthIn, synthOut)
		w.waitForIdle()
		expectSamples(t, scrape(t, w.metrics),
			`studio_ready{namespace="music",studio="practice-room"} 1`,
			`studio_instruments_ready{namespace="music",studio="practice-room"} 0`,
		)

		// A Studio with no instruments, and a deleted Mixer, have no series.
		w.api.put(studio.StudiosPath, practiceRoom())
		w.api.remove(studio.MixersPath, "rack")
		w.waitForIdle()
		body := scrape(t, w.metrics)
		expectSamples(t, body, `studio_ready{namespace="music",studio="practice-room"} 0`)
		for _, gone := range []string{"studio_instruments_ready{", "studio_backing_tracks_ready{", "studio_playback_ready{", "studio_mixer_ready{", "studio_mixer_reachable{"} {
			if strings.Contains(body, gone) {
				t.Errorf("the scrape still has %s", gone)
			}
		}
	})
}

func TestARefusedWriteCountsAsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.refusals = 1 })
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		if body := scrape(t, w.metrics); strings.Contains(body, `studio_reconcile_errors_total{kind="Studio"} 0`) || strings.Contains(body, `studio_reconcile_duration_seconds_count{kind="Studio"} 0`) {
			t.Errorf("the scrape has no pass and no error of a Studio, want both:\n%s", body)
		}
	})
}

func TestTheListenerServesUntilTheContextEnds(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	client, server := net.Pipe()
	listener := &oneConnection{connections: make(chan net.Conn, 1), closed: make(chan struct{})}
	listener.connections <- server
	done := make(chan struct{})
	go func() {
		defer close(done)
		newMetrics("dev").serve(ctx, listener)
	}()
	go func() { _, _ = io.WriteString(client, "GET /metrics HTTP/1.0\r\n\r\n") }()
	answer, err := io.ReadAll(client)
	if err != nil || !strings.Contains(string(answer), "liken_build_info") {
		t.Errorf("the listener answered %q, %v, want the metrics", answer, err)
	}
	stop()
	<-done
}

// oneConnection is an in-memory listener.
type oneConnection struct {
	connections chan net.Conn
	closed      chan struct{}
}

func (l *oneConnection) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *oneConnection) Close() error   { close(l.closed); return nil }
func (l *oneConnection) Addr() net.Addr { return &net.TCPAddr{} }

type podMonitor struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   map[string]string `json:"metadata"`
	Spec       struct {
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		PodMetricsEndpoints []struct {
			Port        string           `json:"port"`
			Relabelings []map[string]any `json:"relabelings"`
		} `json:"podMetricsEndpoints"`
	} `json:"spec"`
}

func TestThePodMonitorScrapesTheOperator(t *testing.T) {
	pod := readManifest[appsv1.Deployment](t, "deploy/operator.yaml", "kind: Deployment").Spec.Template
	monitor := readManifest[podMonitor](t, "deploy/monitoring/podmonitor.yaml", "kind: PodMonitor")
	if got := monitor.Spec.Selector.MatchLabels["app"]; got == "" || got != pod.Labels["app"] {
		t.Errorf("the PodMonitor selects app=%s, want %s", got, pod.Labels["app"])
	}
	port := corev1.ContainerPort{Name: monitor.Spec.PodMetricsEndpoints[0].Port, ContainerPort: 9200}
	if ports := pod.Spec.Containers[0].Ports; len(ports) != 1 || ports[0] != port {
		t.Errorf("the container has the ports %+v, want %+v", ports, port)
	}
	address := ""
	for _, variable := range pod.Spec.Containers[0].Env {
		if variable.Name == metricsAddressVariable {
			address = variable.Value
		}
	}
	if address != ":9200" {
		t.Errorf("%s is %q, want :9200", metricsAddressVariable, address)
	}
}

// The dashboard and the manual name only series that the operator serves,
// and the manual names each one.
func TestTheDashboardAndTheManualNameTheServedSeries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newMidiWorld(t)
		w.api.put(studio.StudiosPath, withPlainTrack(withSynth(practiceRoom())))
		w.run(t)
		served := map[string]bool{}
		for _, family := range regexp.MustCompile(`(?m)^# TYPE (studio_[a-z_]+) `).FindAllStringSubmatch(scrape(t, w.metrics), -1) {
			served[family[1]] = true
		}
		const dashboard, manual = "deploy/monitoring/dashboards/studio-operator.json", "docs/content/docs/reference/metrics.md"
		for _, path := range []string{dashboard, manual} {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			if path == dashboard && !json.Valid(raw) {
				t.Errorf("%s isn't JSON", path)
			}
			named := map[string]bool{}
			for _, name := range regexp.MustCompile(`\bstudio_[a-z_]+\b`).FindAllString(string(raw), -1) {
				named[strings.TrimSuffix(strings.TrimSuffix(name, "_bucket"), "_count")] = true
			}
			for name := range named {
				if !served[name] {
					t.Errorf("%s names %s, which the operator doesn't serve", path, name)
				}
			}
			for name := range served {
				if path == manual && !named[name] {
					t.Errorf("%s doesn't name %s", path, name)
				}
			}
		}
	})
}
