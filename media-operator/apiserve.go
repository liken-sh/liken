package main

// The api role uses no hardware, so it runs no pod informer and does
// not look up its node. It reads the Player of each request from the
// API server. It calls the display and audio APIs over mutual TLS with
// the leaf that it signs for itself (apiidentity.go).

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// The redirects build their Location header from the display and audio
// URLs. MEDIA_API_PUBLIC_BASE replaces the request's own origin as the
// server in the OpenAPI document, for callers that reach the API under
// a public name. The memory limit in deploy/api.yaml is sized for the
// default of four compositions, one ffmpeg process each.
const (
	apiAddressVariable         = "MEDIA_API_ADDRESS"
	apiDisplayURLVariable      = "MEDIA_API_DISPLAY_URL"
	apiAudioURLVariable        = "MEDIA_API_AUDIO_URL"
	apiMaxCompositionsVariable = "MEDIA_API_MAX_COMPOSITIONS"
	apiPublicBaseVariable      = "MEDIA_API_PUBLIC_BASE"
)

const (
	defaultAPIAddress      = ":8443"
	defaultDisplayURL      = "https://display-api.liken-system.svc"
	defaultAudioURL        = "https://audio-api.liken-system.svc"
	defaultMaxCompositions = 4
	defaultAPINamespace    = "liken-system"
)

// The trust bundles that the Deployment projects from the signers of
// the display and audio APIs, with optional: true. The kubelet writes no
// file for a signer that has no bundle, such as on a cluster with no
// audio-operator, so media-api starts without it and refuses only the
// calls to that API. Each call reads its file again, and the kubelet
// replaces the file when a CA of the signer changes.
const siblingTrustDirectory = "/var/run/liken.sh/sibling-cas"

var siblingTrustFiles = map[string]string{
	upstreamDisplay: "display-api.pem",
	upstreamAudio:   "audio-api.pem",
}

// apiContainerName is this role's container in deploy/api.yaml. The
// role reads its release version from that container's image tag.
const apiContainerName = "api"

// serverReadHeaderTimeout bounds how long this API waits for a
// caller's request headers. The server has no write timeout, because a
// capture runs for as long as the caller keeps reading it.
const serverReadHeaderTimeout = 10 * time.Second

// serverIdleTimeout closes a keep-alive connection that has no request
// in progress. Each request verifies the client's certificate again,
// and the close makes a client open a new connection with a new
// handshake after a pause.
const serverIdleTimeout = 2 * time.Minute

// apiServer is the state that all requests share.
type apiServer struct {
	client   *apiclient.Client
	auth     *authorizer
	upstream *upstreamClient
	metrics  *apiMetrics
	// recorder posts the Captured Event on a Player. A nil recorder
	// posts nothing.
	recorder *events.Recorder

	display    string
	audio      string
	publicBase string
	ffmpeg     string

	maxCompositions int
	compositions    chan struct{}

	ready     atomic.Bool
	now       func() time.Time
	idleTicks <-chan time.Time
	log       func(apiLogLine)

	// identity is media-api's leaf and the media CAs. A nil identity
	// trusts no media leaf.
	identity *apiIdentity
	// tls is the TLS versions and groups that the listener accepts.
	tls podtls.Settings

	// The cluster's client certificate authority. It is a value, not a
	// pointer, so a handshake never dereferences nil.
	anchors clientAnchors
}

func (s *apiServer) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// takeComposition reserves one of the maxCompositions places for an
// ffmpeg process and returns the function that releases it, or false
// when every place is taken. It does not wait. The caller responds 503
// with Retry-After, because a client that waited would keep its
// connection open for a capture that might never start.
func (s *apiServer) takeComposition() (func(), bool) {
	select {
	case s.compositions <- struct{}{}:
		return func() { <-s.compositions }, true
	default:
		return nil, false
	}
}

// origin is the server URL that the OpenAPI document gives: the
// configured public base, or else the origin that the request used.
func (s *apiServer) origin(e *apiExchange) string {
	if s.publicBase != "" {
		return s.publicBase
	}
	return "https://" + e.request.Host
}

// apiLogLine is the JSON line that each request writes to standard
// output. It never includes the caller's token or a hash of it.
type apiLogLine struct {
	ID            string   `json:"id"`
	Route         string   `json:"route"`
	Method        string   `json:"method"`
	Subject       string   `json:"subject,omitempty"`
	Status        int      `json:"status"`
	Bytes         int64    `json:"bytes"`
	HeaderSeconds float64  `json:"headerSeconds"`
	StreamSeconds float64  `json:"streamSeconds"`
	Upstreams     []string `json:"upstreams,omitempty"`
	OffsetSeconds float64  `json:"offsetSeconds,omitempty"`
	FFmpeg        string   `json:"ffmpeg,omitempty"`
}

func (e *apiExchange) finish() {
	if e.status == 0 {
		e.status = http.StatusOK
	}
	headerAt := e.headerAt
	if headerAt.IsZero() {
		headerAt = e.server.clock()
	}
	header := headerAt.Sub(e.started)
	e.server.metrics.observeRequest(e.route, e.request.Method, e.status, header)
	if e.server.log == nil {
		return
	}
	e.server.log(apiLogLine{
		ID:            e.id,
		Route:         e.route,
		Method:        e.request.Method,
		Subject:       e.subject,
		Status:        e.status,
		Bytes:         e.bytes,
		HeaderSeconds: header.Seconds(),
		StreamSeconds: e.server.clock().Sub(e.started).Seconds(),
		Upstreams:     e.upstreams,
		OffsetSeconds: e.offset,
		FFmpeg:        e.ffmpeg,
	})
}

func writeLogLine(line apiLogLine) {
	body, err := json.Marshal(line)
	if err != nil {
		return
	}
	fmt.Fprintln(os.Stdout, string(body))
}

// siblingClients are the HTTP clients for requests to the display and
// audio APIs, which this file calls the siblings. Each one presents
// media-api's leaf and trusts only its sibling's CA, so a leaf of one
// sibling cannot stand in for the other.
func siblingClients(settings podtls.Settings, certificate func() (*tls.Certificate, error), directory string,
	dial func(ctx context.Context, network, address string) (net.Conn, error)) map[string]*http.Client {
	clients := map[string]*http.Client{}
	for upstream, file := range siblingTrustFiles {
		clients[upstream] = siblingClient(settings, certificate, podtls.TrustFiles(filepath.Join(directory, file)), dial)
	}
	return clients
}

// siblingClient reads the certificate and the trust at each handshake,
// so a new leaf or a rotated CA applies to the next connection without
// a restart. The configuration has no server name, so net/http checks
// the sibling's leaf against the host of its URL.
func siblingClient(settings podtls.Settings, certificate func() (*tls.Certificate, error),
	trust func() (*x509.CertPool, error), dial func(ctx context.Context, network, address string) (net.Conn, error)) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext:     dial,
		TLSClientConfig: settings.ClientConfig(certificate, trust, ""),
		IdleConnTimeout: 30 * time.Second,
	}}
}

// serviceAccountToken reads this API's own token. apiServerResponds
// sends it in a TokenReview.
func serviceAccountToken() (string, error) {
	token, err := os.ReadFile(serviceAccountDir + "/token")
	if err != nil {
		return "", fmt.Errorf("reading the service account token: %w", err)
	}
	return string(token), nil
}

// firstReadWait is how long runAPI waits for the first read of the
// cluster's client CA ConfigMap before it starts to listen.
const firstReadWait = 10 * time.Second

func writeReport(line string) { fmt.Fprintln(os.Stderr, line) }

// runAPI starts the api role. It starts the metrics before the steps
// that can fail, so those failures show in the metrics. It exits when
// it has no API client or a setting is wrong, because it cannot serve
// without them. It listens once it has signed its own leaf, which on a
// new cluster waits until the signer has minted the CA. A sibling that
// is not installed leaves that sibling's trust file absent, and only the
// calls to that sibling fail.
func runAPI() {
	client, err := inClusterClient(0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the in-cluster configuration: %v\n", err)
		os.Exit(1)
	}
	// The signer's writes go through a client whose requests end before
	// another replica can take the Lease (leader.go).
	signerClient, err := inClusterClient(requestTimeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the in-cluster configuration: %v\n", err)
		os.Exit(1)
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the in-cluster configuration for the watches: %v\n", err)
		os.Exit(1)
	}
	watcher, err := informer.ForConfig(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "building the watch client: %v\n", err)
		os.Exit(1)
	}
	pod := apiRuntime{client: client, signer: signerClient, watcher: watcher, lease: config}
	server, err := pod.start(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	address := environmentOr(apiAddressVariable, defaultAPIAddress)
	inner, err := net.Listen("tcp", address)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listening on %s: %v\n", address, err)
		os.Exit(1)
	}
	if err := server.listener().Serve(server.tlsListener(inner)); err != nil {
		fmt.Fprintf(os.Stderr, "serving on %s: %v\n", address, err)
		os.Exit(1)
	}
}

// The signer has a bounded write client because its term can end
// while the same replica continues serving captures.
type apiRuntime struct {
	client, signer *apiclient.Client
	watcher        dynamic.Interface
	lease          *rest.Config
}

func (p apiRuntime) start(ctx context.Context) (*apiServer, error) {
	client, watcher := p.client, p.watcher
	namespace := os.Getenv(podNamespaceVariable)
	if namespace == "" {
		namespace = defaultAPINamespace
	}
	version := containerVersion(client, apiContainerName)
	metrics := newAPIMetrics(version)
	metrics.serve(os.Getenv(metricsAddressVariable))

	tlsSettings, err := podtls.ReadSettings(os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("reading the TLS settings: %w", err)
	}
	signerSettings, err := podcertificates.ReadSettings(os.Getenv, podcertificates.DefaultVariables, podcertificates.DefaultSettings())
	if err != nil {
		return nil, fmt.Errorf("reading the signer settings: %w", err)
	}
	if err := deleteOldServingSecret(client, namespace); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", apiComponent, err)
	}

	go runSigner(ctx, p.signer, watcher, p.lease, namespace, os.Getenv(podNameVariable), signerSettings, os.Stderr)

	identity := newAPIIdentity(client, namespace, signerSettings.LeafLifetime, metrics, writeReport)
	go identity.follow(ctx, watcher)

	auth := newAuthorizer(client)
	server := &apiServer{
		client:   client,
		auth:     auth,
		metrics:  metrics,
		recorder: events.New(ctx, client, apiComponent, events.Options{}),
		upstream: &upstreamClient{
			clients: siblingClients(tlsSettings, identity.certificate, siblingTrustDirectory,
				(&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}).DialContext),
			metrics: metrics,
			clock:   func(string) time.Time { return time.Now() },
		},
		display:         environmentOr(apiDisplayURLVariable, defaultDisplayURL),
		audio:           environmentOr(apiAudioURLVariable, defaultAudioURL),
		publicBase:      os.Getenv(apiPublicBaseVariable),
		ffmpeg:          "ffmpeg",
		maxCompositions: compositionLimit(),
		now:             time.Now,
		log:             writeLogLine,
		identity:        identity,
		tls:             tlsSettings,
	}
	server.compositions = make(chan struct{}, server.maxCompositions)

	// A first read of the client CA ConfigMap that times out is not
	// fatal. Without it this API still serves every caller that sends a
	// token or a media leaf, and the watch loads the ConfigMap when the
	// API server or the permission to read it comes back.
	anchorRead := make(chan struct{})
	go keepClientAnchors(ctx, watcher, &server.anchors, writeReport, anchorRead)
	firstRead, cancelFirstRead := context.WithTimeout(ctx, firstReadWait)
	if !awaitSynced(firstRead, anchorRead) {
		fmt.Fprintf(os.Stderr, "the ConfigMap %s/%s was not read within %s, so media-api starts without it and loads it when it appears\n",
			clientCANamespace, clientCAConfigMap, firstReadWait)
	}
	cancelFirstRead()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-identity.signed:
	}
	if apiServerResponds(auth) {
		server.ready.Store(true)
	}

	return server, nil
}

// listener sets a timeout on reading request headers and an idle
// timeout, and no read or write timeout. A capture has no known length,
// so a write timeout would cut every stream at the deadline. The idle
// timeout does not cut a capture: net/http applies it only while a
// connection has no request in progress, between the requests of an
// HTTP/1.1 connection or when an HTTP/2 connection has no open stream.
// So a capture that is discarding data until its begin offset keeps
// its connection. The connections that it serves have completed their
// handshake in tlsListener.
func (s *apiServer) listener() *http.Server {
	return &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: serverReadHeaderTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

// tlsListener completes each handshake before net/http reads the
// connection, and counts each result in the handshake metrics.
func (s *apiServer) tlsListener(inner net.Listener) net.Listener {
	return podtls.Listen(inner, s.tlsConfig(), podtls.Observer{
		Handshake: s.metrics.observeHandshake,
		Failed:    s.metrics.observeHandshakeFailure,
	})
}

// tlsConfig returns the TLS configuration for the listener. The leaf
// and the client CAs are read at each handshake, so a new leaf or a
// rotated CA applies to the next connection without a restart.
//
// VerifyClientCertIfGiven means that a caller with no client
// certificate is still checked by its token, and a caller that sends
// one has it verified before any route runs. NextProtos lists the
// protocols that net/http would have negotiated, because the listener
// completes the handshake before net/http sees the connection.
func (s *apiServer) tlsConfig() *tls.Config {
	config := s.tls.ServerConfig(s.identity.certificate, s.clientCAs, tls.VerifyClientCertIfGiven)
	perClient := config.GetConfigForClient
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		served, err := perClient(hello)
		if err != nil {
			return nil, err
		}
		served.NextProtos = []string{"h2", "http/1.1"}
		return served, nil
	}
	return config
}

// clientCAs is the pool that a caller's certificate is verified
// against: the cluster's client certificate authority and every media
// CA. certificateCaller tells them apart by the root of the chain.
func (s *apiServer) clientCAs() (*x509.CertPool, error) {
	pool := s.anchors.current().Clone()
	for _, ca := range s.identity.mediaCAs() {
		pool.AddCert(ca)
	}
	return pool, nil
}

// apiServerResponds returns true when a TokenReview of this API's own
// token gets a response from the API server, whether or not the review
// accepts the token. The token's audience is the API server and not
// media-api, so the review normally refuses it. The check tests only
// that TokenReview requests reach the API server and return, because
// every request this API serves needs that.
func apiServerResponds(auth *authorizer) bool {
	token, err := serviceAccountToken()
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the service account token of media-api: %v\n", err)
		return false
	}
	_, err = auth.authenticate(token)
	if err == nil {
		return true
	}
	var refused unauthenticatedError
	if errors.As(err, &refused) {
		return true
	}
	fmt.Fprintf(os.Stderr, "reviewing the service account token of media-api with a TokenReview: %v\n", err)
	return false
}

func environmentOr(variable, fallback string) string {
	if value := os.Getenv(variable); value != "" {
		return value
	}
	return fallback
}

// compositionLimit returns the default for a value that is not an
// integer or is under one, and does not stop start-up, because the rest
// of the API does not depend on the limit.
func compositionLimit() int {
	value, err := strconv.Atoi(os.Getenv(apiMaxCompositionsVariable))
	if err != nil || value < 1 {
		return defaultMaxCompositions
	}
	return value
}
