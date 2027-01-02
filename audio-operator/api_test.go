package main

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// clusterFake is a fake Kubernetes API server for the API under test.
// It reviews tokens and access, serves Sinks and Sources, and records
// the Events that the API posts. It is an HTTP server and not a mock of
// each call, so the API makes the same HTTP requests as in a cluster.
type clusterFake struct {
	mu sync.Mutex

	authenticated bool
	audiences     []string
	who           tokenUserInfo
	allowed       bool
	denyReason    string

	sinks    map[string]Sink
	sources  map[string]Source
	accesses []accessReview

	events *eventstest.Events

	server *apiservertest.Server
}

func newClusterFake(t *testing.T) *clusterFake {
	t.Helper()
	fake := &clusterFake{
		authenticated: true,
		audiences:     []string{apiAudience},
		who: tokenUserInfo{
			Username: "system:serviceaccount:liken-system:listener",
			UID:      "1f0e3dad-9990-4f65-8b2c-77b3f2a27c81",
			Groups:   []string{"system:authenticated"},
		},
		allowed: true,
		sinks:   map[string]Sink{},
		sources: map[string]Source{},
		events:  &eventstest.Events{},
	}
	fake.server = apiservertest.Start(t, fake.events.Around(http.HandlerFunc(fake.serve)))
	return fake
}

func (f *clusterFake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == tokenReviewPath:
		var sent tokenReview
		_ = json.NewDecoder(r.Body).Decode(&sent)
		sent.Status = tokenReviewStatus{
			Authenticated: f.authenticated,
			Audiences:     f.audiences,
			User:          f.who,
			Error:         "invalid bearer token",
		}
		_ = json.NewEncoder(w).Encode(&sent)
	case r.URL.Path == accessReviewPath:
		var sent accessReview
		_ = json.NewDecoder(r.Body).Decode(&sent)
		f.accesses = append(f.accesses, sent)
		sent.Status = accessReviewStatus{Allowed: f.allowed, Denied: !f.allowed, Reason: f.denyReason}
		_ = json.NewEncoder(w).Encode(&sent)
	case strings.HasPrefix(r.URL.Path, SinksPath+"/"):
		name := strings.TrimPrefix(r.URL.Path, SinksPath+"/")
		held, found := f.sinks[name]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(&held)
	case strings.HasPrefix(r.URL.Path, SourcesPath+"/"):
		name := strings.TrimPrefix(r.URL.Path, SourcesPath+"/")
		held, found := f.sources[name]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(&held)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// recorded returns the Events that the API posted, after the recorder
// writes every queued Event. synctest.Wait returns when the recorder's
// goroutine blocks on an empty queue, so the caller must run inside a
// synctest bubble.
func (f *clusterFake) recorded() []events.Event {
	synctest.Wait()
	return f.events.List()
}

// reviewed returns the SubjectAccessReviews that the API sent, so a
// test can check which caller they name.
func (f *clusterFake) reviewed() []accessReview {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]accessReview(nil), f.accesses...)
}

func (f *clusterFake) refuses(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowed, f.denyReason = false, reason
}

// apiHarness is the API under test, with a fake cluster and a fake
// capture container that it talks to.
type apiHarness struct {
	cluster   *clusterFake
	container *containerFake
	server    *apiServer
	serving   *apiservertest.Server
	lines     *loggedLines

	// ca is the CA of the API's own signer, and media the CAs of
	// media-operator's signer that the API trusts.
	ca       *podcertificatestest.CA
	identity *apiIdentity
	media    []*x509.Certificate
}

// loggedLines collects the request log lines of the API, so a test
// reads them instead of the process's standard output.
type loggedLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *loggedLines) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *loggedLines) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.lines) == 0 {
		return ""
	}
	return l.lines[len(l.lines)-1]
}

// containerFake is a fake capture server that the forwarder reaches in
// place of a pod's IP address.
type containerFake struct {
	mu       sync.Mutex
	status   int
	body     []byte
	failure  *captureFailure
	requests []forwardedRequest
	stream   http.HandlerFunc
	server   *apiservertest.Server
}

// forwardedRequest is one request that the API sent to the capture
// server. Body is empty for a question about a node.
type forwardedRequest struct {
	Path          string
	Authorization string
	Body          captureRequest
}

func newContainerFake(t *testing.T) *containerFake {
	t.Helper()
	fake := &containerFake{status: http.StatusOK, body: []byte("RIFFsamples")}
	fake.server = apiservertest.Start(t, http.HandlerFunc(fake.serve))
	return fake
}

func (f *containerFake) serve(w http.ResponseWriter, r *http.Request) {
	sent, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(sent))
	request := forwardedRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")}
	if r.Method == http.MethodPost {
		_ = json.Unmarshal(sent, &request.Body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, request)
	// A test that sets stream writes the whole response. The lock is
	// released first, so a long stream does not block the fake's other
	// methods.
	if write := f.stream; write != nil {
		f.mu.Unlock()
		write(w, r)
		return
	}
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case f.failure != nil:
		w.WriteHeader(failureAnswers[f.failure.Reason].status)
		_ = json.NewEncoder(w).Encode(f.failure)
	case r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(captureFormat{Rate: 48000, Channels: 2})
	default:
		w.WriteHeader(f.status)
		_, _ = w.Write(f.body)
	}
}

func (f *containerFake) called() []forwardedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forwardedRequest(nil), f.requests...)
}

func (f *containerFake) fails(reason, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure = &captureFailure{Reason: reason, Message: message}
}

// streams makes write produce the response to each request that the
// fake receives, for a test that controls when the bytes arrive.
func (f *containerFake) streams(write func(http.ResponseWriter)) {
	f.answers(func(w http.ResponseWriter, _ *http.Request) { write(w) })
}

// answers makes write produce the response from each request.
func (f *containerFake) answers(write http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stream = write
}

func newAPIHarness(t *testing.T) *apiHarness {
	t.Helper()
	cluster := newClusterFake(t)
	container := newContainerFake(t)

	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	identity.adopt(ca.Authority)
	harness := &apiHarness{ca: ca, identity: identity}

	client := apiclient.New(apiservertest.Host, cluster.server.Client(), "")
	server := newAPIServer(client, podtls.DefaultSettings(), identity, newAPIMetrics("dev"))
	server.trust.media = func() []*x509.Certificate { return harness.media }
	// The forwarder reaches the fake container over plain HTTP. The
	// tests in capturetls_test.go cover the forwarder's TLS.
	server.relay.client = container.server.Client()
	server.relay.scheme = "http"
	server.relay.address = strings.TrimPrefix(apiservertest.Host, "http://")
	server.recorder = events.New(t.Context(), client, apiComponent, events.Options{Log: io.Discard})
	harnessLines := &loggedLines{}
	server.log = harnessLines.add
	server.pods.put(samplePod("node-1"))

	harness.cluster, harness.container, harness.server, harness.lines = cluster, container, server, harnessLines
	harness.serving = apiservertest.Start(t, server)
	return harness
}

func samplePod(node string) pod {
	held := pod{}
	held.Metadata.Name = "audio-capture-" + node
	held.Spec.NodeName = node
	held.Status.PodIP = "10.42.0.7"
	held.Status.ContainerStatuses = []struct {
		Name  string `json:"name"`
		Ready bool   `json:"ready"`
	}{{Name: captureContainer, Ready: true}}
	return held
}

// addSink adds a Sink to the fake cluster. machine is status.node, the
// Kubernetes node of the endpoint, and pipewireNode is status.nodeName,
// the PipeWire node that a stream targets.
func (h *apiHarness) addSink(name, machine, pipewireNode string) {
	h.cluster.mu.Lock()
	defer h.cluster.mu.Unlock()
	h.cluster.sinks[name] = Sink{
		Metadata: EndpointMeta{Name: name, UID: "9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d"},
		Status: SinkStatus{EndpointStatus: EndpointStatus{
			Node:           machine,
			NodeName:       pipewireNode,
			ConnectionType: "usb",
		}},
	}
}

// drillMachine and drillPipeWireNode are a status.node and a
// status.nodeName that a Sink on liken-1 reported. The values differ in
// form, so a test fails when the API uses one in place of the other.
const (
	drillMachine      = "liken-1"
	drillPipeWireNode = "liken.audio.card1-pcm0"
)

func (h *apiHarness) call(t *testing.T, method, target string, headers http.Header) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, apiservertest.Host+target, nil)
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer a.b.c")
	for key, values := range headers {
		request.Header[key] = values
	}
	answer, err := h.serving.Client().Do(request)
	if err != nil {
		t.Fatalf("calling %s %s: %v", method, target, err)
	}
	t.Cleanup(func() { _ = answer.Body.Close() })
	return answer
}

func TestTheDiscoveryDocumentNeedsATokenAndNoGrant(t *testing.T) {
	harness := newAPIHarness(t)
	harness.cluster.refuses("no RBAC policy allows this request")

	answer := harness.call(t, http.MethodGet, "/v1/audio", nil)
	if answer.StatusCode != http.StatusOK {
		t.Fatalf("the discovery document returned %s, want 200 OK", answer.Status)
	}
	if got := answer.Header.Get("Content-Type"); got != documentType {
		t.Errorf("the type is %q, want %s", got, documentType)
	}
	if got := answer.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("a document says Cache-Control: %q, want no-cache", got)
	}
	if answer.Header.Get("ETag") == "" {
		t.Error("a document carries no ETag")
	}
	var document discoveryDocument
	if err := json.NewDecoder(answer.Body).Decode(&document); err != nil {
		t.Fatalf("decoding the discovery document: %v", err)
	}
	if document.OpenAPI != "/v1/audio/openapi.json" {
		t.Errorf("the discovery document names %q, want /v1/audio/openapi.json", document.OpenAPI)
	}
}

func TestADocumentRespondsToIfNoneMatchWithA304(t *testing.T) {
	harness := newAPIHarness(t)
	first := harness.call(t, http.MethodGet, "/v1/audio", nil)
	tag := first.Header.Get("ETag")
	_, _ = io.Copy(io.Discard, first.Body)

	second := harness.call(t, http.MethodGet, "/v1/audio",
		http.Header{"If-None-Match": {tag}})
	if second.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match returned %s, want 304 Not Modified", second.Status)
	}
	if got := second.Header.Get("ETag"); got != tag {
		t.Errorf("the 304 says ETag: %q, want %q", got, tag)
	}
	if got := second.Header.Get("Vary"); got != "Accept" {
		t.Errorf("the 304 says Vary: %q, want Accept", got)
	}
	body, _ := io.ReadAll(second.Body)
	if len(body) != 0 {
		t.Errorf("the 304 carried %d bytes, want none", len(body))
	}
}

func TestTheServedOpenAPINamesTheRequestsOwnOrigin(t *testing.T) {
	harness := newAPIHarness(t)
	answer := harness.call(t, http.MethodGet, "/v1/audio/openapi.json", nil)
	if answer.StatusCode != http.StatusOK {
		t.Fatalf("the OpenAPI document returned %s, want 200 OK", answer.Status)
	}
	if got := answer.Header.Get("Content-Type"); got != openAPIType {
		t.Errorf("the type is %q, want %q", got, openAPIType)
	}
	var document struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
	}
	if err := json.NewDecoder(answer.Body).Decode(&document); err != nil {
		t.Fatalf("decoding the OpenAPI document: %v", err)
	}
	if len(document.Servers) != 1 || !strings.HasPrefix(document.Servers[0].URL, "http://") {
		t.Errorf("the served document names the servers %v, want one http:// origin", document.Servers)
	}
}

func TestAConfiguredPublicBaseWinsOverTheRequestsOrigin(t *testing.T) {
	harness := newAPIHarness(t)
	harness.server.publicBase = "https://audio.example.test"
	answer := harness.call(t, http.MethodGet, "/v1/audio/openapi.json", nil)
	var document struct {
		Servers []struct {
			URL string `json:"url"`
		} `json:"servers"`
	}
	if err := json.NewDecoder(answer.Body).Decode(&document); err != nil {
		t.Fatalf("decoding the OpenAPI document: %v", err)
	}
	if len(document.Servers) != 1 || document.Servers[0].URL != "https://audio.example.test" {
		t.Errorf("the served document names the servers %v, want https://audio.example.test", document.Servers)
	}
}

func TestARequestWithNoTokenIsAChallengeWithTheRealmAlone(t *testing.T) {
	harness := newAPIHarness(t)
	request, _ := http.NewRequest(http.MethodGet, apiservertest.Host+"/v1/audio", nil)
	answer, err := harness.serving.Client().Do(request)
	if err != nil {
		t.Fatalf("calling with no token: %v", err)
	}
	defer func() { _ = answer.Body.Close() }()
	if answer.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a request with no token returned %s, want 401 Unauthorized", answer.Status)
	}
	if got := answer.Header.Get("WWW-Authenticate"); got != `Bearer realm="audio-api"` {
		t.Errorf("the challenge is %q, want Bearer realm=\"audio-api\"", got)
	}
}

func TestARefusedTokenCarriesTheReviewsWords(t *testing.T) {
	harness := newAPIHarness(t)
	harness.cluster.mu.Lock()
	harness.cluster.authenticated = false
	harness.cluster.mu.Unlock()

	answer := harness.call(t, http.MethodGet, "/v1/audio", nil)
	if answer.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a refused token returned %s, want 401 Unauthorized", answer.Status)
	}
	got := answer.Header.Get("WWW-Authenticate")
	if !strings.Contains(got, `error="invalid_token"`) ||
		!strings.Contains(got, "invalid bearer token") {
		t.Errorf("the challenge is %q, want error=\"invalid_token\" with the review's words", got)
	}
}

func TestATapWithoutTheGrantIsRefusedBeforeAnythingIsRead(t *testing.T) {
	harness := newAPIHarness(t)
	harness.cluster.refuses(`no RBAC policy matched`)
	// The Sink does not exist. The response must still be 403, so it
	// does not reveal which names exist.
	answer := harness.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
	if answer.StatusCode != http.StatusForbidden {
		t.Fatalf("a request with no grant returned %s, want 403 Forbidden", answer.Status)
	}
	want := `Bearer realm="audio-api", error="insufficient_scope", scope="sinks/audio"`
	if got := answer.Header.Get("WWW-Authenticate"); got != want {
		t.Errorf("the challenge is %q, want %q", got, want)
	}
	if len(harness.container.called()) != 0 {
		t.Error("a refused request reached the capture container")
	}
}

// Every response carries a Vary header and the service-desc and
// service-doc Link headers (plans/completed/09-capture-audio-over-http.md).
// The body of an error response does not carry the links, so the
// headers are the only place a client finds them.
func TestEveryErrorCarriesVaryAndTheServiceLinks(t *testing.T) {
	cases := []struct {
		name   string
		status int
		drive  func(*apiHarness) *http.Response
	}{
		{"an unmatched path", http.StatusNotFound, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/levels", nil)
		}},
		{"a method the API does not serve", http.StatusMethodNotAllowed, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodPost, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"a request with no token", http.StatusUnauthorized, func(h *apiHarness) *http.Response {
			request, _ := http.NewRequest(http.MethodGet, apiservertest.Host+"/v1/audio", nil)
			answer, err := h.serving.Client().Do(request)
			if err != nil {
				t.Fatalf("calling with no token: %v", err)
			}
			t.Cleanup(func() { _ = answer.Body.Close() })
			return answer
		}},
		{"a request with no grant", http.StatusForbidden, func(h *apiHarness) *http.Response {
			h.cluster.refuses("no RBAC policy matched")
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"a query the grammar refuses", http.StatusBadRequest, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav?t=7,5", nil)
		}},
		{"a name the cluster does not have", http.StatusNotFound, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"an endpoint that is away", http.StatusConflict, func(h *apiHarness) *http.Response {
			h.addSink("kitchen", "", "")
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"a node with no container", http.StatusServiceUnavailable, func(h *apiHarness) *http.Response {
			h.addSink("kitchen", "node-9", drillPipeWireNode)
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"an Accept the route cannot serve", http.StatusNotAcceptable, func(h *apiHarness) *http.Response {
			h.addSink("kitchen", "node-1", drillPipeWireNode)
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio",
				http.Header{"Accept": {"audio/mpeg"}})
		}},
		{"a problem the container returned", http.StatusInternalServerError, func(h *apiHarness) *http.Response {
			h.addSink("kitchen", "node-1", drillPipeWireNode)
			h.container.fails("WrongTarget", "PipeWire linked the tap to another node")
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"OPTIONS", http.StatusNoContent, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodOptions, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
	}
	for _, row := range cases {
		harness := newAPIHarness(t)
		answer := row.drive(harness)
		if answer.StatusCode != row.status {
			t.Errorf("%s returned %s, want %d", row.name, answer.Status, row.status)
		}
		if got := answer.Header.Get("Vary"); got != "Accept" {
			t.Errorf("%s says Vary: %q, want Accept", row.name, got)
		}
		link := answer.Header.Get("Link")
		if !strings.Contains(link, `rel="service-desc"`) ||
			!strings.Contains(link, `rel="service-doc"`) {
			t.Errorf("%s says Link: %q, want service-desc and service-doc links", row.name, link)
		}
		_, _ = io.Copy(io.Discard, answer.Body)
	}
}

// Authentication runs before the query is parsed, so the log line of a
// 400 for a bad query still names the caller.
func TestTheLogNamesTheCallerOnEveryStatus(t *testing.T) {
	cases := []struct {
		name   string
		status int
		drive  func(*apiHarness) *http.Response
	}{
		{"a query the grammar refuses", http.StatusBadRequest, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav?t=7,5", nil)
		}},
		{"a request with no grant", http.StatusForbidden, func(h *apiHarness) *http.Response {
			h.cluster.refuses("no RBAC policy matched")
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"an Accept the route cannot serve", http.StatusNotAcceptable, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio",
				http.Header{"Accept": {"audio/mpeg"}})
		}},
		{"a name the cluster does not have", http.StatusNotFound, func(h *apiHarness) *http.Response {
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
		{"an endpoint that is away", http.StatusConflict, func(h *apiHarness) *http.Response {
			h.addSink("kitchen", "", drillPipeWireNode)
			return h.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav", nil)
		}},
	}
	for _, row := range cases {
		harness := newAPIHarness(t)
		answer := row.drive(harness)
		if answer.StatusCode != row.status {
			t.Errorf("%s returned %s, want %d", row.name, answer.Status, row.status)
		}
		_, _ = io.Copy(io.Discard, answer.Body)
		line := harness.lines.last()
		if !strings.Contains(line, "user=system:serviceaccount:liken-system:listener") {
			t.Errorf("%s logged %q, want user=system:serviceaccount:liken-system:listener", row.name, line)
		}
		if strings.Contains(line, "user=-") {
			t.Errorf("%s logged %q, want a line that names the caller and not user=-", row.name, line)
		}
	}
}
