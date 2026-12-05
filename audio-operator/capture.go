package main

// The capture pods of the DaemonSet audio-capture run this binary in
// capture mode, one on each node. For each tap, the pod finds the
// PipeWire node, records the requested span with pw-record, encodes it,
// and streams it to the audio API. The API relays the status, headers,
// and body unchanged, and adds only the Vary, Content-Location, Link,
// and Content-Disposition headers. So each 400, 404, 500, and 503 is
// written here, and its detail carries the text of the error behind
// it: the query parser's, pw-dump's, or pw-record's.
//
// The pod serves the taps on port 9201, which the DaemonSet names
// capture, with mutual TLS (capturetls.go). It serves /metrics,
// /healthz, and /readyz on port 9200, which it names metrics, over
// plain HTTP, because the kubelet and Prometheus have no client
// certificate, and these routes give out no sound.
//
// A tap route here always ends in a format extension, because the API
// negotiates the format before it forwards a request.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

const (
	captureAddressVariable = "CAPTURE_ADDRESS"
	captureMetricsVariable = "METRICS_ADDRESS"
	captureTapsVariable    = "CAPTURE_TAPS"
)

// defaultCaptureTaps is the limit on taps that run at once when
// CAPTURE_TAPS is unset. Each tap runs a pw-record process and an
// encoder on the node, and a request over the limit gets a 503. Several
// taps can record one endpoint, because PipeWire links each stream to
// the monitor ports on its own.
const defaultCaptureTaps = 4

// retryAfterSeconds is the Retry-After value of every 503, in the
// capture pods and in the audio API.
const retryAfterSeconds = "5"

type captureServer struct {
	version  string
	readings *captureMetrics
	taps     chan struct{}

	// A test replaces graph and start, so that it needs no PipeWire
	// daemon, and log, to read the line that each tap writes.
	graph func(ctx context.Context) ([]byte, error)
	start func(ctx context.Context, plan tapPlan) (*runningTap, error)
	log   func(string)

	// now gives the time that a request arrives. The begin and end
	// offsets of the span count from that time.
	now func() time.Time

	// ready answers /readyz. capture reads the leaf for each probe, and
	// a test reads audio_capture_ready.
	ready func() bool
}

func capture() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	settings, err := podtls.ReadSettings(os.Getenv)
	if err != nil {
		fatal("reading the TLS settings: %v", err)
	}
	readings := newCaptureMetrics(version)
	server := newCaptureServer(readings, captureTapLimit())
	credentials, probe := credentialsReporting(
		podtls.CredentialFile(environmentOr(captureCredentialsVariable, captureCredentialsFile)), readings)
	trust := podtls.TrustFiles(environmentOr(captureTrustVariable, captureTrustFile))
	server.ready = probe
	// The first read sets audio_capture_ready before the first probe.
	server.ready()

	metrics, err := net.Listen("tcp", environmentOr(captureMetricsVariable, ":9200"))
	if err != nil {
		fatal("listening for metrics: %v", err)
	}
	go server.serveMetrics(ctx, metrics)

	address := environmentOr(captureAddressVariable, ":9201")
	inner, err := net.Listen("tcp", address)
	if err != nil {
		fatal("listening for captures on %s: %v", address, err)
	}
	fmt.Printf("%s: serving captures on %s and metrics on %s\n", DriverName, inner.Addr(), metrics.Addr())
	config := captureTLSConfig(settings, credentials, trust, podNamespace())
	listener := podtls.Listen(inner, config, readings.handshakes(listenerCapture))
	if err := server.serve(ctx, listener); err != nil {
		fatal("the capture listener stopped: %v", err)
	}
}

// environmentOr answers the variable, or fallback when it is empty.
func environmentOr(variable, fallback string) string {
	if value := os.Getenv(variable); value != "" {
		return value
	}
	return fallback
}

func newCaptureServer(readings *captureMetrics, taps int) *captureServer {
	return &captureServer{
		version:  version,
		readings: readings,
		taps:     make(chan struct{}, taps),
		graph:    dumpGraph,
		start:    startTap,
		now:      time.Now,
		log:      func(line string) { fmt.Println(line) },
		ready:    readings.isReady,
	}
}

// captureTapLimit returns the tap limit from the environment. A value
// that is not a positive integer gives the default, so a typo does not
// leave the node unable to run any tap.
func captureTapLimit() int {
	if value := os.Getenv(captureTapsVariable); value != "" {
		if limit, err := strconv.Atoi(value); err == nil && limit > 0 {
			return limit
		}
	}
	return defaultCaptureTaps
}

// serve serves the taps on listener, whose connections have completed
// their handshakes, until ctx ends.
func (s *captureServer) serve(ctx context.Context, listener net.Listener) error {
	serving := &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       keepAliveTimeout,
	}
	go func() {
		<-ctx.Done()
		_ = serving.Close()
	}()
	if err := serving.Serve(listener); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// serveMetrics serves the probes and the metrics until ctx ends.
func (s *captureServer) serveMetrics(ctx context.Context, listener net.Listener) {
	serving := &http.Server{
		Handler:           s.metricsHandler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       keepAliveTimeout,
	}
	go func() {
		<-ctx.Done()
		_ = serving.Close()
	}()
	if err := serving.Serve(listener); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "the metrics listener stopped: %v\n", err)
	}
}

// handler serves the taps.
func (s *captureServer) handler() http.Handler {
	return http.HandlerFunc(s.handleRequest)
}

// metricsHandler serves /metrics, /healthz, and /readyz. /readyz
// answers 503 while the pod cannot read its leaf, which audio_capture_ready
// also shows.
func (s *captureServer) metricsHandler() http.Handler {
	served := http.NewServeMux()
	served.Handle("/metrics", captureRegistryHandler(s.readings))
	served.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writePlain(w, http.StatusOK, "ok")
	})
	served.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !s.ready() {
			writePlain(w, http.StatusServiceUnavailable, "the capture pod cannot read its leaf")
			return
		}
		writePlain(w, http.StatusOK, "ok")
	})
	return served
}

func writePlain(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintln(w, text)
}

// handleRequest checks the route, the method, and the query in the
// order that the API checks them. The handshake has already checked
// that audio-api sent the request. It reads the PipeWire graph
// only after those checks, because the read runs pw-dump.
func (s *captureServer) handleRequest(w http.ResponseWriter, r *http.Request) {
	at := s.now()
	id := requestID()
	route, name, found := matchRoute(r.URL.Path)
	if !found || !s.serves(route) {
		// The no-node problem type means a missing endpoint, so a path
		// that is no route gets the blank type.
		s.refuse(w, r, http.StatusNotFound, problemBlank, id,
			fmt.Sprintf("this capture pod serves no route at %s", r.URL.Path))
		return
	}
	if !allowsMethod(r.Method) {
		w.Header().Set("Allow", allowHeader())
		s.refuse(w, r, http.StatusMethodNotAllowed, problemBlank, id,
			fmt.Sprintf("%s is not one of the methods that this route allows: %s", r.Method, allowHeader()))
		return
	}
	if r.Method == http.MethodOptions {
		w.Header().Set("Allow", allowHeader())
		w.WriteHeader(http.StatusNoContent)
		return
	}
	query, err := parseCaptureQuery(route, r.URL.RawQuery)
	if err != nil {
		s.refuse(w, r, http.StatusBadRequest, problemBlank, id, err.Error())
		return
	}
	form, _ := representationFor(route.Extension)
	direction := directionSink
	if route.Resource == "sources" {
		direction = directionSource
	}

	document, err := s.graph(r.Context())
	if err != nil {
		s.readings.failed(failureConnect)
		w.Header().Set("Retry-After", retryAfterSeconds)
		s.refuse(w, r, http.StatusServiceUnavailable, problemBlank, id, err.Error())
		return
	}
	format, err := resolveNode(document, name, direction)
	if err != nil {
		s.readings.failed(failureTarget)
		s.refuse(w, r, http.StatusNotFound, problemNoNode, id, err.Error())
		return
	}

	// The info route returns only the rate and channel count from the
	// graph. The API merges them with the Sink or Source.
	if route.Kind == routeInfo {
		writeJSON(w, r.Method, http.StatusOK, captureFormatDocument{
			Node:     name,
			Rate:     format.Rate,
			Channels: format.Channels,
		})
		return
	}

	// A HEAD response has the headers of the GET response and no body
	// (RFC 9110 section 9.3.2), so no pw-record or encoder starts.
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", form.ContentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Accept-Ranges", "none")
		w.WriteHeader(http.StatusOK)
		return
	}

	select {
	case s.taps <- struct{}{}:
		defer func() { <-s.taps }()
	default:
		s.readings.failed(failureLimit)
		w.Header().Set("Retry-After", retryAfterSeconds)
		s.refuse(w, r, http.StatusServiceUnavailable, problemCaptureBusy, id,
			fmt.Sprintf("this node already runs its limit of %d taps", cap(s.taps)))
		return
	}

	s.stream(w, r, tapPlan{
		Route:     route,
		Node:      name,
		Direction: direction,
		Form:      form,
		Format:    format,
		Query:     query,
		RequestID: id,
		Stream:    streamName(id),
	}, at)
}

// serves reports whether this capture pod handles the route. A tap route
// must have a format extension, because the API always forwards one.
// The info route is served here because only the capture pod reads the
// PipeWire graph, which gives the rate and the channel count.
func (s *captureServer) serves(route apiRoute) bool {
	if route.Kind == routeInfo {
		return true
	}
	return route.Kind == routeTap && route.Extension != ""
}

// captureFormatDocument is the body of the info route. A tap on the
// endpoint records at this rate and channel count.
type captureFormatDocument struct {
	Node     string `json:"node"`
	Rate     int    `json:"rate"`
	Channels int    `json:"channels"`
}

// refuse writes an RFC 9457 problem document with the status.
func (s *captureServer) refuse(w http.ResponseWriter, r *http.Request,
	status int, kind, id, detail string) {
	writeProblem(w, r.Method, newProblem(kind, status, detail, instanceOf(r.URL.Path, id)))
}

// allowsMethod reports whether the routes of the capture pod and of the
// audio API accept the method.
func allowsMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

func allowHeader() string {
	return "GET, HEAD, OPTIONS"
}
