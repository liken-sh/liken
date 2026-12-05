package main

// audio-api is the Deployment in liken-system that serves the capture
// API. For each request it authenticates and authorizes the caller,
// reads the Sink or Source, finds the pod of the capture container on
// the endpoint's node, and relays the stream from that pod. audio-api
// keeps no state, and only the capture container touches PipeWire.
//
// The public listener serves HTTPS, because anything on the network
// path can replay a bearer token sent over plain HTTP, and because Go
// serves HTTP/2 only over TLS. It accepts TLS 1.3 and the hybrid
// post-quantum key exchange groups by default, and TLS_MIN_VERSION and
// TLS_KEY_EXCHANGE_GROUPS change that (kubernetes/podtls).
//
// Requests through the API server's services/proxy are not supported,
// because the proxy strips the caller's identity. Version 1 of the API
// sends no CORS headers, so a browser can reach it only from the same
// origin, through a port-forward.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// Environment variables of this Deployment. API_ADDRESS is the address
// the public listener binds. PUBLIC_BASE is the origin that the served
// OpenAPI document names, for an ingress that puts the API under a
// different host name.
const (
	apiAddressVariable = "API_ADDRESS"
	publicBaseVariable = "PUBLIC_BASE"
)

// apiService is the name of the audio-api Service, which the API's
// leaf names.
const apiService = "audio-api"

// apiServer is the http.Handler of the public listener, with the
// clients and caches behind it.
type apiServer struct {
	client   *apiclient.Client
	review   *reviewer
	access   *authorizer
	pods     *podIndex
	relay    *forwarder
	anchors  *clientAnchors
	trust    callerTrust
	readings *apiMetrics

	// publicBase is the origin the served OpenAPI document names. When
	// it is empty, the document names the request's own origin.
	publicBase string

	// now is the clock that times each request and each stream for the
	// metrics and the log line.
	now func() time.Time

	// recorder posts the Captured Events (apievents.go).
	recorder *events.Recorder

	// log receives the line that each request writes. When it is nil,
	// the line goes to standard output. A test sets it to read the lines.
	log func(string)
}

// serveAPI runs the audio-api mode until SIGINT or SIGTERM.
func serveAPI() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	settings, err := podtls.ReadSettings(os.Getenv)
	if err != nil {
		fatal("reading the TLS settings: %v", err)
	}
	certificates, err := podcertificates.ReadSettings(os.Getenv, podcertificates.DefaultVariables,
		podcertificates.DefaultSettings())
	if err != nil {
		fatal("reading the signer's settings: %v", err)
	}
	client, err := apiclient.InCluster(apiclient.InClusterOptions{})
	if err != nil {
		fatal("reading the in-cluster config: %v", err)
	}
	namespace := podNamespace()
	if err := deleteLegacySecrets(client, namespace); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", apiComponent, err)
	}

	readings := newAPIMetrics(version)
	identity := newAPIIdentity(namespace, certificates.LeafLifetime)
	identity.signed = readings.certificateExpiry
	server := newAPIServer(client, settings, identity, readings)
	server.recorder = events.New(ctx, client, apiComponent, events.Options{})

	// The cluster's client CA loads before the listener starts, so the
	// first handshake verifies against it. A failed load is logged and
	// not fatal, because a caller that sends a bearer token does not need
	// the CA, and the watch below loads it when the RBAC grant or the API
	// server is back.
	if err := server.anchors.load(client); err != nil {
		fmt.Fprintf(os.Stderr, "reading the cluster's client authority: %v\n", err)
	}
	watcher, err := informer.InCluster()
	if err != nil {
		fatal("reading the in-cluster config for the watches: %v", err)
	}
	complain := func(err error) { fmt.Fprintf(os.Stderr, "%s: %v\n", apiComponent, err) }
	followClientAuthority(ctx, watcher, server.anchors, complain)
	followCA(ctx, watcher, client, namespace, certificates.LeafLifetime, identity, complain)
	watchPods(ctx, watcher, namespace, server.pods)
	go runSigner(ctx, watcher, namespace, certificates)

	if address := os.Getenv("METRICS_ADDRESS"); address != "" {
		metrics, err := net.Listen("tcp", address)
		if err != nil {
			fatal("listening for metrics: %v", err)
		}
		fmt.Printf("%s: serving metrics on %s\n", apiComponent, metrics.Addr())
		go serveAPIMetrics(ctx, metrics, readings, identity.ready)
	}

	address := os.Getenv(apiAddressVariable)
	if address == "" {
		address = ":8443"
	}
	inner, err := net.Listen("tcp", address)
	if err != nil {
		fatal("listening for requests on %s: %v", address, err)
	}
	fmt.Printf("%s: serving the capture API on %s\n", apiComponent, inner.Addr())
	listener := podtls.Listen(inner, apiTLSConfig(settings, identity, server.trust), readings.handshakes(listenerAPI))

	serving := &http.Server{
		Handler:           server,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       keepAliveTimeout,
	}
	go func() {
		<-ctx.Done()
		_ = serving.Close()
	}()
	if err := serving.Serve(listener); err != nil && ctx.Err() == nil {
		fatal("the capture API stopped: %v", err)
	}
}

func newAPIServer(client *apiclient.Client, settings podtls.Settings, identity *apiIdentity, readings *apiMetrics) *apiServer {
	anchors := &clientAnchors{}
	media := os.Getenv(mediaCAVariable)
	if media == "" {
		media = mediaCAFile
	}
	return &apiServer{
		client:     client,
		review:     newReviewer(client, apiAudience),
		access:     newAuthorizer(client),
		pods:       newPodIndex(),
		relay:      newForwarder(settings, identity),
		anchors:    anchors,
		trust:      callerTrust{cluster: anchors.current, own: identity.trusted, media: trustFile(media)},
		readings:   readings,
		publicBase: os.Getenv(publicBaseVariable),
		now:        time.Now,
	}
}

// followClientAuthority watches the ConfigMap of the cluster's client
// CA, so a rotation of the CA takes effect without a restart. The API
// never writes the ConfigMap, so it uses the watch's copy.
func followClientAuthority(ctx context.Context, watcher dynamic.Interface, anchors *clientAnchors, complain func(error)) {
	authority := informer.One{Resource: configMapResource, Namespace: clientCANamespace, Name: clientCAConfigMap,
		What: "the ConfigMap " + clientCAConfigMap}
	informer.WatchOne(ctx, watcher, authority, func(published *configMap) {
		if err := anchors.adopt(published); err != nil {
			complain(fmt.Errorf("reading the cluster's client authority: %w", err))
		}
	}, nil)
}

// followCA watches the CA's Secret, and reads the CA from the API
// server after each change, in every replica. The leader's signer
// writes the Secret, so a replica that does not lead learns of a new CA
// from this watch.
func followCA(ctx context.Context, watcher dynamic.Interface, client *apiclient.Client, namespace string,
	leafLifetime time.Duration, identity *apiIdentity, complain func(error)) {
	held := informer.One{Resource: secretResource, Namespace: namespace, Name: apiCASecret,
		What: "the Secret " + apiCASecret}
	informer.WatchOne(ctx, watcher, held, func(*unstructured.Unstructured) {
		authority, err := podcertificates.ReadAuthority(ctx, client, namespace, apiCASecret, leafLifetime)
		if errors.Is(err, podcertificates.ErrNoCA) {
			return
		}
		if err != nil {
			complain(err)
			return
		}
		identity.adopt(authority)
	}, nil)
}

// serveAPIMetrics serves the metrics registry and the health probes on
// the metrics port until ctx ends.
func serveAPIMetrics(ctx context.Context, listener net.Listener, readings *apiMetrics, ready func() bool) {
	serving := &http.Server{
		Handler:           apiRegistryHandler(readings, ready),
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
