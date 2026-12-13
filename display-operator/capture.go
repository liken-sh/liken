package main

// The capture server is the only process on a node that reads frames
// from the compositor. It runs in the display-capture DaemonSet, and
// serves the info and capture routes over mutual TLS, and only to
// display-api. The kubelet writes its leaf from the signer
// display.liken.sh/api into the pod, and the trust bundle of that
// signer beside it. A client must present a leaf of that signer whose
// URI SAN names display-api's ServiceAccount, or its handshake fails
// before any route runs. The metrics and the probes are on a second,
// plain HTTP port, because the kubelet and Prometheus have no client
// certificate, and those routes give out no frame.
//
// It allows one capture per output by default. The compositor's
// framebuffer source turns off hardware planes and forces a repaint
// for every frame, so a second capture on the same output would
// double that cost and each capture would get half the frames.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// captureMode is the first argument that starts the binary as the
// capture sidecar. captureComponent is the component label on
// liken_build_info.
const (
	captureMode      = "capture"
	captureComponent = "display-capture"
)

// defaultCaptureAddr serves the captures with mutual TLS. The metrics
// and the probes are on the usual metrics port, 9200.
const defaultCaptureAddr = ":9201"

// captureSocketPath is the Wayland socket that the layout module opens
// for the capture server alone. It is in the host directory
// /var/run/display-capture, which the compositor's pod and this pod
// mount, and not in XDG_RUNTIME_DIR, because the CDI spec mounts that
// directory into every consumer container, and a consumer must not be
// able to capture the screen.
const captureSocketPath = "/var/run/display-capture/wayland-capture"

// The files of the projected volume: the credential bundle of the
// podCertificate source, with the key and the leaf, and the trust
// bundle of the clusterTrustBundle source, with the signer's CAs.
const (
	captureCredentialPath = "/var/run/secrets/display.liken.sh/credentials.pem"
	captureTrustPath      = "/var/run/secrets/display.liken.sh/trust.pem"
)

// capturePerOutput is the environment variable that sets how many
// captures can run on one output at once. The default is 1, for the
// reason at the top of this file.
const capturePerOutput = "CAPTURE_PER_OUTPUT"

// captureConversion is the environment variable that selects the
// ffmpeg conversion graph, softwareGraph or vaapiGraph, in place of the
// probe in chooseConversion. The sidecar chooses once at startup,
// because a graph that cannot be built fails the same way on every
// request.
const (
	captureConversion = "CAPTURE_CONVERSION"
	softwareGraph     = "software"
	vaapiGraph        = "vaapi"
)

// conversionProbeTimeout limits the startup probe, which converts one
// 64 by 64 frame. A probe that runs this long means that the GPU
// driver does not respond.
const conversionProbeTimeout = 20 * time.Second

// captureOpenTimeout is how long the client waits for the compositor
// at each step: the connection, the registry, the output's events,
// and each frame.
const captureOpenTimeout = 5 * time.Second

// captureServer serves the sidecar's routes. running lists the
// captures in progress on each connector.
type captureServer struct {
	readings   *captureMetrics
	socketPath string
	device     string
	perOutput  int
	now        func() time.Time
	frames     func(time.Duration) frameTicker

	mu       sync.Mutex
	running  map[string][]*runningCapture
	software bool
}

// runningCapture records when a capture ends, so the 503 to the next
// caller can say how long to wait. ends is the zero time when the
// capture lasts until its client disconnects.
type runningCapture struct {
	ends time.Time
}

// serveCaptureSidecar runs the capture server until SIGINT or SIGTERM.
// It refuses to start with a TLS setting that it cannot use.
func serveCaptureSidecar() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	settings, err := podtls.ReadSettings(os.Getenv)
	if err != nil {
		fatal("the TLS settings: %v", err)
	}
	namespace := envOr("POD_NAMESPACE", sidecarNamespace)
	credential := podtls.CredentialFile(envOr("CAPTURE_CREDENTIALS", captureCredentialPath))
	trust := podtls.TrustFiles(envOr("CAPTURE_TRUST", captureTrustPath))
	ready := func() bool {
		_, err := credential()
		return err == nil
	}
	readings := newCaptureMetrics(captureComponent, version, ready)

	// A node with no render node still starts the capture server, so the
	// pod does not restart in a loop. It serves its metrics, and
	// chooseConversion selects the CPU graph.
	device, err := renderNode(driRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "finding the render node: %v\n", err)
	}

	server := &captureServer{
		readings:   readings,
		socketPath: envOr("CAPTURE_SOCKET", captureSocketPath),
		device:     device,
		perOutput:  perOutputLimit(),
		now:        time.Now,
		frames:     startFrameTicker,
		running:    map[string][]*runningCapture{},
		software:   chooseConversion(ctx, device),
	}
	readings.converting(server.usesSoftwareConversion())

	metricsAddress := envOr("METRICS_ADDR", defaultMetricsAddr)
	metrics, err := net.Listen("tcp", metricsAddress)
	if err != nil {
		fatal("the metrics listener on %s: %v", metricsAddress, err)
	}
	go serveProcess(ctx, metrics, processHandler(readings.registry, ready))

	address := envOr("CAPTURE_ADDR", defaultCaptureAddr)
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fatal("the capture listener on %s: %v", address, err)
	}
	fmt.Printf("%s: serving captures on %s through %s\n", captureComponent, address, server.socketPath)
	config := captureServerTLS(settings, credential, trust, namespace)
	secured := podtls.Listen(listener, config, readings.handshakes().observer(captureListener))
	serving := &http.Server{Handler: server, ReadHeaderTimeout: headerDeadline, IdleTimeout: idleTimeout}
	go func() {
		<-ctx.Done()
		_ = serving.Close()
	}()
	if err := serving.Serve(secured); err != nil && ctx.Err() == nil {
		fatal("the capture listener stopped: %v", err)
	}
}

// captureServerTLS is the configuration of the capture listener. It
// requires a client leaf of the signer whose URI SAN names display-api's
// ServiceAccount in the namespace, so a leaf of any other pod fails its
// handshake, as a client with no leaf does.
func captureServerTLS(settings podtls.Settings, credential func() (*tls.Certificate, error),
	trust func() (*x509.CertPool, error), namespace string) *tls.Config {
	config := settings.ServerConfig(credential, trust, tls.RequireAndVerifyClientCert)
	admitted := podcertificates.ServiceAccountURI(signerDomain, namespace, apiServiceName)
	perClient := config.GetConfigForClient
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		chosen, err := perClient(hello)
		if err != nil {
			return nil, err
		}
		chosen.VerifyConnection = func(state tls.ConnectionState) error { return onlyClient(state, admitted) }
		return chosen, nil
	}
	return config
}

// onlyClient accepts a verified client leaf with exactly one URI SAN,
// and that URI is the admitted one. A leaf of this signer has one URI
// SAN, so a leaf with more is not one that the signer issued.
func onlyClient(state tls.ConnectionState, admitted string) error {
	if len(state.VerifiedChains) == 0 || len(state.VerifiedChains[0]) == 0 {
		return errors.New("the client presented no verified certificate")
	}
	leaf := state.VerifiedChains[0][0]
	if len(leaf.URIs) == 1 && leaf.URIs[0].String() == admitted {
		return nil
	}
	return fmt.Errorf("the client's leaf names %v, and only %s may capture", leaf.URIs, admitted)
}

// chooseConversion returns true when the sidecar converts frames on
// the CPU, and false when it converts them in scale_vaapi on the GPU.
// A value of CAPTURE_CONVERSION is used as given, because a person can
// know about a driver fault that the probe does not find. With no
// value, a node with no render node uses the CPU, and any other node
// uses the GPU when the probe succeeds.
func chooseConversion(ctx context.Context, device string) bool {
	switch envOr(captureConversion, "") {
	case softwareGraph:
		fmt.Printf("%s: %s is set to the software conversion, so this node converts on the CPU\n",
			captureComponent, captureConversion)
		return true
	case vaapiGraph:
		fmt.Printf("%s: %s is set to the GPU graph, so this node converts in scale_vaapi\n",
			captureComponent, captureConversion)
		return false
	}
	if device == "" {
		fmt.Printf("%s: no render node, so this node converts on the CPU\n", captureComponent)
		return true
	}
	probe, stop := context.WithTimeout(ctx, conversionProbeTimeout)
	defer stop()
	if err := probeConversion(probe, device); err != nil {
		fmt.Printf("%s: %s has no VA-API post-processing, so this node converts on the CPU: %v\n",
			captureComponent, device, err)
		return true
	}
	fmt.Printf("%s: %s converts in scale_vaapi\n", captureComponent, device)
	return false
}

// perOutputLimit returns 1 when CAPTURE_PER_OUTPUT is not a positive
// integer.
func perOutputLimit() int {
	value, err := strconv.Atoi(envOr(capturePerOutput, "1"))
	if err != nil || value < 1 {
		return 1
	}
	return value
}

// ServeHTTP serves the info and capture routes. The listener has
// already refused every client but display-api.
func (s *captureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := newRequestID()
	head := r.Method == http.MethodHead
	route, connector, matched := matchRoute(r.URL.Path)
	if !matched || route.kind == documentRoute {
		writeFault(w, notFound(fmt.Sprintf("the capture server has no route at %s", r.URL.Path)), r.URL.Path, id, head)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeFault(w, methodNotAllowed(fmt.Sprintf("the capture server does not accept the method %s", r.Method)), r.URL.Path, id, head)
		return
	}
	if route.kind == infoRoute {
		s.answerInfo(w, r, connector, id, head)
		return
	}
	s.answerCapture(w, r, route, connector, id, head)
}

// answerInfo opens a Wayland connection for each request and closes
// it after, so the sidecar keeps no connection to the compositor while
// no one captures.
func (s *captureServer) answerInfo(w http.ResponseWriter, r *http.Request, connector, id string, head bool) {
	session, err := openCapture(s.socketPath, connector, captureOpenTimeout)
	if err != nil {
		writeFault(w, s.compositorFault(connector, err), r.URL.Path, id, head)
		return
	}
	defer func() { _ = session.close() }()

	screen := session.screen()
	body, err := renderJSON(screenInfo{
		Width:      screen.Width,
		Height:     screen.Height,
		Scale:      screen.Scale,
		Refresh:    screen.Refresh,
		Formats:    screenMediaTypes(),
		Codecs:     h264Codecs(clipWidth(screen.Width), clipHeight(screen), defaultFramerate("video/mp4")),
		Conversion: s.conversionName(),
	})
	if err != nil {
		writeFault(w, upstreamFailed(err.Error()), r.URL.Path, id, head)
		return
	}
	w.Header().Set("Content-Type", jsonMediaType)
	if head {
		return
	}
	_, _ = w.Write(body)
}

// compositorFault returns a 500 when weston refused the capture with
// a failed event, because a retry gets the same refusal. Any other
// error, such as a missing socket, a closed connection, or a timeout,
// is a 503, because a retry can succeed.
func (s *captureServer) compositorFault(connector string, err error) *fault {
	var refused *captureFailure
	if errors.As(err, &refused) {
		s.readings.failed(deniedReason)
		return captureDenied(refused.Message)
	}
	s.readings.failed(compositorReason)
	return unavailable(problemNoNode, fmt.Sprintf("the compositor on %s: %v", connector, err))
}

// take reserves one capture on a connector and returns the function
// that releases it. When the connector already has perOutput captures
// running, it returns a 503 whose detail gives the end of the oldest.
func (s *captureServer) take(connector string, ends time.Time) (func(), *fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.running[connector]
	if len(held) >= s.perOutput {
		s.readings.failed(busyReason)
		return nil, unavailable(problemCaptureBusy, fmt.Sprintf(
			"%s is being captured %s", connector, until(held[0].ends)))
	}
	capture := &runningCapture{ends: ends}
	s.running[connector] = append(held, capture)
	return func() { s.release(connector, capture) }, nil
}

// release removes the capture's own entry. Captures end in any order,
// and an entry left behind for an ended clip would put its past end
// time in the 503 detail.
func (s *captureServer) release(connector string, capture *runningCapture) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := slices.DeleteFunc(s.running[connector], func(c *runningCapture) bool { return c == capture })
	if len(held) == 0 {
		delete(s.running, connector)
		return
	}
	s.running[connector] = held
}

// until returns the end of a capture for the 503 detail.
func until(ends time.Time) string {
	if ends.IsZero() {
		return "until its client closes"
	}
	return "until " + ends.UTC().Format(time.RFC3339)
}

// answerCapture parses the query again, after display-api has
// validated it, so the sidecar does not depend on its caller's checks.
func (s *captureServer) answerCapture(w http.ResponseWriter, r *http.Request, route apiRoute, connector, id string, head bool) {
	mediaType := route.mediaType
	if mediaType == "" {
		chosen, ok := chooseType(r.Header.Get("Accept"), screenMediaTypes())
		if !ok {
			writeFault(w, notAcceptable(r.Header.Get("Accept"), screenAcceptable(connector)), r.URL.Path, id, head)
			return
		}
		mediaType = chosen
	}
	chosen, f := parseSelection(r.URL.RawQuery, mediaType)
	if f != nil {
		writeFault(w, f, r.URL.Path, id, head)
		return
	}
	if head {
		w.Header().Set("Content-Type", contentTypeOf(mediaType))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		return
	}

	ends := time.Time{}
	if chosen.Time.HasEnd {
		ends = s.now().Add(seconds(chosen.Time.End))
	}
	done, f := s.take(connector, ends)
	if f != nil {
		writeFault(w, f, r.URL.Path, id, head)
		return
	}
	defer done()

	if f := s.stream(w, r, connector, mediaType, chosen); f != nil {
		writeFault(w, f, r.URL.Path, id, head)
	}
}

// report logs the first frame of a capture: the output's size and
// scale, the DRM fourcc that the compositor sent, the ffmpeg
// -pixel_format for it, the socket, and the conversion graph, so a
// person does not have to infer them from ffmpeg's log of its input.
func (s *captureServer) report(connector string, screen captureScreen, mediaType string) {
	fmt.Printf("the capture of %s: %s at %dx%d scale %d, fourcc %s (%#08x) as %s, %s, %s conversion\n",
		connector, mediaType, screen.Width, screen.Height, screen.Scale,
		fourccName(screen.Format), screen.Format, screen.PixelFormat,
		s.socketPath, s.conversionName())
}

// reportMidStream logs an error after the response began. The status
// line is already sent, so the error cannot become a problem document.
func (s *captureServer) reportMidStream(connector string, err error) {
	fmt.Fprintf(os.Stderr, "the capture of %s ended after the response began: %v\n", connector, err)
}

// reportEnded logs a capture that ended while its caller still read.
// A mode change ends a capture this way, because the compositor
// destroys the output and the connection closes. The line gives the
// size that the capture encoded and the output's size now, so a person
// can tell a mode change from a compositor that stopped.
func (s *captureServer) reportEnded(connector string, was captureScreen, err error) {
	fmt.Fprintf(os.Stderr, "the capture of %s ended at %dx%d: %v%s\n",
		connector, was.Width, was.Height, err, s.sizeNow(connector))
}

// sizeNow returns the output's size now, or the error when the
// compositor does not respond, which is common while it restarts after
// a mode change.
func (s *captureServer) sizeNow(connector string) string {
	session, err := openCapture(s.socketPath, connector, captureOpenTimeout)
	if err != nil {
		return fmt.Sprintf("; %s has no screen now: %v", connector, err)
	}
	defer func() { _ = session.close() }()
	screen := session.screen()
	return fmt.Sprintf("; %s serves %dx%d now", connector, screen.Width, screen.Height)
}
