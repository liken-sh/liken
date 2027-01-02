package main

// The display API forwards a capture from the capture server on a node
// to its caller. The hop is mutual TLS with leaves of the signer
// display.liken.sh/api: the API presents the leaf that it signed for
// itself, and the capture server presents the leaf that the kubelet
// wrote into its pod. The response is an image of the screen, and the
// pod network does not encrypt it.
//
// The API dials each capture server by its pod IP, which no leaf can
// name. The signer names each capture leaf <node>.display-capture, from
// the node of the kubelet that sent the request, and the API verifies
// that name for the node of the pod it dialed. A capture pod on one node
// cannot then answer for the screen of another. The transport keeps
// connections by address, and a new pod can take an old pod's IP on
// another node, so the API keeps one client for each node, each with its
// own server name.

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// sidecarPort is the port of the capture server's mutual TLS
// listener. Its metrics and probes are on 9200, over plain HTTP.
const sidecarPort = 9201

// problemReadLimit is how much of a capture server's response body the
// API reads to decode a captureFailure or a screenFacts, so an
// unexpected large body is not read into memory. A problem document is a
// few hundred bytes.
const problemReadLimit = 8 << 10

type sidecarClient struct {
	// forNode answers the client for the capture server of a node.
	// newSidecarClient sets it. A test of a fake without TLS sets http
	// in its place.
	forNode func(node string) *http.Client
	http    *http.Client
	// port is a field so that a test can reach a capture server that
	// listens on a port the kernel chose.
	port int
}

// newSidecarClient returns the client with the default TLS settings,
// which are the fixed ones of the capture server.
func newSidecarClient(identity *apiIdentity) *sidecarClient {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}
	return &sidecarClient{port: sidecarPort, forNode: newNodeClients(podtls.DefaultSettings(), identity, dialer.DialContext).forNode}
}

// nodeClients keeps one client for each node, whose TLS configuration
// verifies the node's name in the capture server's leaf.
type nodeClients struct {
	settings podtls.Settings
	identity *apiIdentity
	dial     func(ctx context.Context, network, address string) (net.Conn, error)

	mu      sync.Mutex
	clients map[string]*http.Client
}

func newNodeClients(settings podtls.Settings, identity *apiIdentity,
	dial func(ctx context.Context, network, address string) (net.Conn, error)) *nodeClients {
	return &nodeClients{settings: settings, identity: identity, dial: dial, clients: map[string]*http.Client{}}
}

func (n *nodeClients) forNode(node string) *http.Client {
	n.mu.Lock()
	defer n.mu.Unlock()
	if client, ok := n.clients[node]; ok {
		return client
	}
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: n.settings.ClientConfig(n.identity.certificate, n.identity.trusted, nodeServerName(node)),
			DialContext:     n.dial,
			IdleConnTimeout: 30 * time.Second,
		},
	}
	n.clients[node] = client
	return client
}

// client answers the client for the capture server of the pod's node.
func (c *sidecarClient) client(node string) *http.Client {
	if c.forNode != nil {
		return c.forNode(node)
	}
	return c.http
}

// request builds the request to the capture server on pod: a POST of
// the body, or a GET when the body is nil.
func (c *sidecarClient) request(ctx context.Context, pod sidecarPod, path string, body *captureRequest) (*http.Request, error) {
	address := fmt.Sprintf("https://%s%s", net.JoinHostPort(pod.IP, strconv.Itoa(c.port)), path)
	if body == nil {
		return http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", jsonMediaType)
	// A capture changes nothing, so net/http can send the request again
	// when the server closed the idle connection that it chose. net/http
	// reads this key and doesn't send an empty list of values.
	req.Header["Idempotency-Key"] = nil
	return req, nil
}

// open sends a request to the capture server and returns the response
// of a 200, with the function that cancels the request, which the
// caller calls when it has read the body. Any other outcome returns a
// fault: a 504 when no headers arrive within deadline, the fault of the
// server's own failure, a 502 for any other response, or what dialFault
// returns for a request that got no response.
func (c *sidecarClient) open(ctx context.Context, pod sidecarPod, path string, body *captureRequest,
	deadline time.Duration) (*http.Response, context.CancelFunc, *fault) {
	bounded, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(deadline, cancel)
	req, err := c.request(bounded, pod, path, body)
	if err != nil {
		timer.Stop()
		cancel()
		return nil, nil, unreachable(pod, err, "cannot be called")
	}
	resp, err := c.client(pod.Node).Do(req)
	stopped := timer.Stop()
	if err != nil {
		cancel()
		if !stopped {
			late := gatewayTimeout(fmt.Sprintf(
				"the display-capture pod on %s sent no headers within %s", pod.Node, deadline))
			late.log = fmt.Sprintf("%s/%s at %s: %v", pod.Namespace, pod.Name, pod.IP, err)
			return nil, nil, late
		}
		return nil, nil, dialFault(pod, err)
	}
	if resp.StatusCode == http.StatusOK {
		// The caller reads the body after open returns, so the
		// request's context must stay live until the caller cancels it.
		return resp, cancel, nil
	}
	relay := relayed(resp)
	drain(resp.Body)
	cancel()
	return nil, nil, relay
}

// dialFault turns the error of a request that got no response into a
// fault. A refused, failed, or unreachable dial is a 503, because a
// retry may clear it. A leaf that names another node is a 503, because
// the pod at that IP is not the node's capture server, and the pod list
// of the API can be behind. A certificate that does not verify is a 503
// too, because during an upgrade the capture container of the earlier
// release still serves a leaf of the earlier CA until its node's
// display-capture pod starts. Any other error is a 502.
// A cancelled request also gets a fault here, and serveCapture checks
// for a caller that hung up before it writes the fault.
//
// The caller's message has the node and the kind of failure. The pod
// address goes to the log only, because a caller who may read screens
// has no need for the cluster's addresses.
func dialFault(pod sidecarPod, err error) *fault {
	refused := unreachable(pod, err, "refused the connection")
	if errors.Is(err, syscall.ECONNREFUSED) {
		return refused
	}
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return unreachable(pod, err, "is not reachable from this API")
	}
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return unreachable(pod, err, "presented the leaf of another node")
	}
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	if errors.As(err, &verification) || errors.As(err, &authority) || errors.As(err, &invalid) {
		return unreachable(pod, err, "did not present a certificate this API trusts")
	}
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Op == "dial" {
		return refused
	}
	broken := upstreamFailed(fmt.Sprintf("the display-capture pod on %s responded with something that is not HTTP", pod.Node))
	broken.log = fmt.Sprintf("%s/%s at %s: %v", pod.Namespace, pod.Name, pod.IP, err)
	return broken
}

func unreachable(pod sidecarPod, err error, because string) *fault {
	f := unavailable(problemUpstreamFailed,
		fmt.Sprintf("the display-capture pod on %s %s", pod.Node, because))
	f.log = fmt.Sprintf("%s/%s at %s: %v", pod.Namespace, pod.Name, pod.IP, err)
	return f
}

// relayed returns the fault for a failure of the capture server, so the
// caller gets the refusal that Weston or the server made. A response
// that is not a captureFailure becomes a 502.
func relayed(resp *http.Response) *fault {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, problemReadLimit))
	if f, known := faultOf(body); known {
		return f
	}
	return upstreamFailed(fmt.Sprintf("the display-capture pod responded %s: %s",
		resp.Status, strings.TrimSpace(string(body))))
}

// info asks the sidecar for the screen's values as the compositor
// reports them on its `wl_output`.
func (c *sidecarClient) info(ctx context.Context, pod sidecarPod, connector string) (screenInfo, *fault) {
	resp, cancel, f := c.open(ctx, pod, sidecarScreenPath(connector), nil, headerDeadline)
	if f != nil {
		return screenInfo{}, f
	}
	defer cancel()
	defer drain(resp.Body)
	var facts screenFacts
	if err := json.NewDecoder(io.LimitReader(resp.Body, problemReadLimit)).Decode(&facts); err != nil {
		return screenInfo{}, upstreamFailed(err.Error())
	}
	return screenInfo{
		Width:      facts.Width,
		Height:     facts.Height,
		Scale:      facts.Scale,
		Refresh:    facts.Refresh,
		Formats:    screenMediaTypes(),
		Codecs:     facts.Codecs,
		Conversion: facts.Conversion,
	}, nil
}

// serveCapture serves one capture request. A HEAD does not call the
// sidecar. A GET sends the response headers after the sidecar returns
// 200, copies the bytes as they arrive, and records a `Captured`
// `Event` when it has written any byte.
func (s *apiServer) serveCapture(w http.ResponseWriter, r *http.Request, route apiRoute,
	name string, screen *Display, mediaType string, chosen captureSelection, who *caller,
	id string, start time.Time, head bool) {
	at := s.now()
	if head {
		s.captureHeaders(w, route, name, mediaType, at)
		w.Header().Set("Content-Type", s.capturedAs(screen, mediaType, chosen))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		s.readings.recordRequest(route.template, r.Method, http.StatusOK, s.now().Sub(start))
		s.logged(r, route, id, "", http.StatusOK, 0, start)
		return
	}

	pod, f := s.reach(screen)
	if f != nil {
		s.refuse(w, r, route, id, start, head, f)
		return
	}
	connector := screen.Status.Connector
	if connector == "" {
		connector = name
	}
	deadline := headerDeadline + time.Duration(chosen.Time.Begin*float64(time.Second))

	request := newCaptureRequest(connector, mediaType, chosen)
	resp, cancel, f := s.sidecar.open(r.Context(), pod, sidecarCapturePath, &request, deadline)
	if f != nil {
		if s.hungUp(r, route, id, start) {
			return
		}
		s.refuse(w, r, route, id, start, head, f)
		return
	}
	defer cancel()
	defer func() { _ = resp.Body.Close() }()

	// The sidecar's Content-Type has the parameters of the stream it is
	// encoding. A clip's codecs parameter then names the level the
	// encoder chose, not a level that the API worked out separately.
	served := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(served, mediaType) {
		served = s.capturedAs(screen, mediaType, chosen)
	}
	s.captureHeaders(w, route, name, mediaType, at)
	s.readings.recordRequest(route.template, r.Method, http.StatusOK, s.now().Sub(start))
	s.readings.streaming(route.aspect, 1)
	defer s.readings.streaming(route.aspect, -1)

	written, truncated := s.stream(w, r, served, resp.Body, cancel, deadline-headerDeadline)
	if written > 0 && s.record != nil {
		s.record(screen, who.Username, route.aspect, mediaType)
	}
	s.logged(r, route, id, truncatedDetail(truncated), http.StatusOK, written, start)
	if truncated && r.Context().Err() == nil {
		panic(http.ErrAbortHandler)
	}
}

// truncatedDetail returns the log detail for a capture whose body the
// sidecar ended early. The log line still has status 200, because the
// headers had been sent, so only the detail shows that the capture is
// incomplete.
func truncatedDetail(truncated bool) string {
	if truncated {
		return "the display-capture pod ended the body part way"
	}
	return ""
}

// stream writes the headers, then copies the sidecar's body to the
// caller. It returns the number of bytes written and whether the body
// ended with an error other than EOF. `nosniff` tells a browser to keep
// the Content-Type, because the bytes are an image or a video and never
// a page.
//
// The flush after the headers sends them at once. Go otherwise holds
// the headers until the body has bytes, and the first byte of a
// capture waits for the `t=` begin time. media-api aligns the tracks
// of a composed stream by the time each track's headers arrive, so
// headers held back would shift this track by the begin time.
//
// The copy flushes after every block, so a browser or mpv plays the
// capture as it arrives and the API holds one block in memory. The idle
// timer calls quiet to end a capture that the sidecar stops writing.
// Its first deadline is the begin time plus idleDeadline, so it does
// not fire while the sidecar discards the part before `t=`, and every
// block resets it to idleDeadline.
func (s *apiServer) stream(w http.ResponseWriter, r *http.Request, served string, body io.Reader,
	quiet context.CancelFunc, begins time.Duration) (int, bool) {
	w.Header().Set("Content-Type", served)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	control := http.NewResponseController(w)
	_ = control.Flush()

	idle := time.AfterFunc(begins+idleDeadline, quiet)
	defer idle.Stop()

	buffer := make([]byte, 64<<10)
	written := 0
	for {
		count, err := body.Read(buffer)
		if count > 0 {
			idle.Reset(idleDeadline)
			sent, writeErr := w.Write(buffer[:count])
			written += sent
			_ = control.Flush()
			if writeErr != nil {
				return written, false
			}
		}
		if err != nil {
			// A body that ends without the final chunk means the sidecar
			// failed after it sent its status line. serveCapture then
			// aborts this response, so the caller does not take it for
			// a complete capture.
			return written, err != io.EOF
		}
		if r.Context().Err() != nil {
			return written, false
		}
	}
}

// clipWidthLimit is the width that the capture server scales a wider
// clip to, when the request names no size.
const clipWidthLimit = 1920

// capturedAs returns the Content-Type that a capture will have,
// computed from the `Display`'s mode. A HEAD reports it because it
// calls no sidecar. A GET uses it when the sidecar's Content-Type does
// not start with the requested media type.
func (s *apiServer) capturedAs(screen *Display, mediaType string, chosen captureSelection) string {
	width, height, _ := screenMode(screen)
	switch {
	case chosen.Width > 0 && width > 0:
		height, width = height*chosen.Width/width, chosen.Width
	case chosen.Height > 0 && height > 0:
		width, height = width*chosen.Height/height, chosen.Height
	case width > clipWidthLimit:
		height, width = height*clipWidthLimit/width, clipWidthLimit
	}
	return captureContentType(mediaType, width, height, chosen.Framerate)
}

// maxDrain limits how much drain reads. The bodies that callers leave
// unread are small documents, and a body larger than this costs less
// to abandon with its connection than to read.
const maxDrain = 4 << 20

// drain reads what the caller left of a sidecar's response body, then
// closes it. Go returns a connection to its pool only when the body
// reaches EOF, so a body closed early costs a new TCP connection and
// TLS handshake on the next request to the same sidecar.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxDrain))
	_ = body.Close()
}
