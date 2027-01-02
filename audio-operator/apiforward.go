package main

// The request from the API to the capture pod on one node. The
// caller's request to the API is the public leg, and the API's request
// to the capture pod is the private leg.
//
// The private leg is mutual TLS. The API presents the leaf that it
// signed in memory (apiidentity.go), and the capture pod accepts only a
// leaf that names the ServiceAccount audio-api (capture/). The
// API dials the pod's IP address, and checks the pod's leaf against
// the CAs of its own signer for the name <node>.audio-capture of the
// node that it meant to reach. The signer writes that name only into
// the leaf of a capture pod on that node, so neither another process
// at that address nor the capture pod of another node can pass as the
// pod.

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
	"sync"
	"syscall"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// capturePort is the containerPort named capture in the DaemonSet
// audio-capture.
const capturePort = 9201

// headerTimeout is how long the capture pod has to send its response
// headers, and forward adds the tap's begin offset to it. idleTimeout
// is how long a body may send nothing before the API ends it. A body
// that keeps sending has no limit, because an open-ended tap runs until
// the caller closes it.
const (
	headerTimeout = 10 * time.Second
	idleTimeout   = 30 * time.Second
)

// The errors of forward. relayFailure returns ErrCaptureRefused as a
// 503, ErrCaptureMalformed as a 502, and ErrCaptureTimeout as a 504.
//
// forward picks the error by how far the request got, not by the error's
// text, because Go's transport reports a server that writes garbage and
// closes as a malformed response, a peek failure, or an unexpected EOF,
// depending on when the close arrives. A connection that was never made,
// a handshake that either side refused, and a leaf that the API does not
// trust are ErrCaptureRefused, because a pod that is still starting or
// that has a leaf of a CA from before a rotation clears on its own.
var (
	ErrCaptureRefused   = errors.New("the capture pod refused the connection")
	ErrCaptureMalformed = errors.New("the API cannot read the capture pod's response")
	ErrCaptureTimeout   = errors.New("the capture pod sent no headers in time")
)

type forwarder struct {
	identity *apiIdentity

	// A test sets scheme, address, and dial to point the forwarder at a
	// fake. address replaces the pod's IP and port. client, when a test
	// sets it, replaces the client of every node.
	port    int
	scheme  string
	address string
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
	client  *http.Client

	mu      sync.Mutex
	clients map[string]*http.Client
}

func newForwarder(identity *apiIdentity) *forwarder {
	return &forwarder{identity: identity, port: capturePort, clients: map[string]*http.Client{}}
}

// transport answers the HTTP client of a node. Each node has its own
// client, because each client checks the leaf for the node's own name.
// A client keeps its connection pool, so taps on the same node reuse a
// connection and its TLS handshake. The client reads the API's leaf and
// CAs at each handshake, so a rotation needs no new client. The TLS
// settings are the defaults, which are the fixed ones of the capture
// server.
func (f *forwarder) transport(node string) *http.Client {
	if f.client != nil {
		return f.client
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if client, found := f.clients[node]; found {
		return client
	}
	dial := f.dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	client := &http.Client{
		Transport: &http.Transport{
			DialContext:     dial,
			TLSClientConfig: podtls.DefaultSettings().ClientConfig(f.identity.certificate, f.identity.pool, captureServerName(node)),
			// The client has no whole-request timeout, because a tap
			// streams for as long as the caller reads it.
			IdleConnTimeout: 60 * time.Second,
		},
	}
	f.clients[node] = client
	return client
}

// forward sends a request to the capture pod and returns its response:
// a POST of the body, or a GET when the body is nil. The caller closes
// the response body, which also cancels the request's context.
func (f *forwarder) forward(ctx context.Context, pod capturePod,
	path string, body *captureRequest, begin time.Duration) (*http.Response, error) {
	client := f.transport(pod.Node)
	request, err := newForwardedRequest(ctx, f.origin(pod)+path, body)
	if err != nil {
		return nil, err
	}

	// A deadline on the request context would also cut off the body, so
	// a timer cancels the request when the headers are late, and forward
	// stops the timer when client.Do returns. The timeout includes begin
	// so that a tap with a begin offset is not cut off before the
	// capture pod responds.
	headers, cancel := context.WithCancel(ctx)
	bound := headerTimeout + begin
	deadline := time.AfterFunc(bound, cancel)
	response, err := client.Do(request.WithContext(headers))
	// The timer caused the error only when it already fired and the
	// caller's context is still live.
	expired := !deadline.Stop() && ctx.Err() == nil
	if err != nil {
		cancel()
		switch {
		case expired:
			return nil, fmt.Errorf("%w within %s: %w", ErrCaptureTimeout, bound, err)
		case !reachable(err), !trusted(err), ctx.Err() != nil:
			return nil, fmt.Errorf("%w: %w", ErrCaptureRefused, err)
		default:
			// The connection was made, and the response could not be
			// read.
			return nil, fmt.Errorf("%w: %w", ErrCaptureMalformed, err)
		}
	}
	response.Body = &cancellingBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

func newForwardedRequest(ctx context.Context, target string, body *captureRequest) (*http.Request, error) {
	if body == nil {
		return http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	// A tap changes nothing, so net/http can send the request again when
	// the server closed the idle connection that it chose. net/http reads
	// this key and doesn't send an empty list of values.
	request.Header["Idempotency-Key"] = nil
	return request, nil
}

// reachable reports whether the connection to the capture pod was made.
// Go reports a failed dial as a net.OpError with Op "dial". The errno
// values are what the kernel returns when nothing listens on the port,
// when the node is gone, and when the pod network is not up.
func reachable(err error) bool {
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Op == "dial" {
		return false
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED),
		errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETUNREACH):
		return false
	}
	return true
}

// trusted reports whether the handshake with the capture pod completed.
// It is false for a leaf that the API's CAs did not sign or that names
// another node, for an alert from a capture pod that refused the API's
// leaf, for a listener that does not speak TLS, and while the API has
// no leaf or no CA of its own.
func trusted(err error) bool {
	var (
		unverified *tls.CertificateVerificationError
		authority  x509.UnknownAuthorityError
		hostname   x509.HostnameError
		invalid    x509.CertificateInvalidError
		alert      tls.AlertError
		record     tls.RecordHeaderError
	)
	switch {
	case errors.As(err, &unverified), errors.As(err, &authority), errors.As(err, &hostname),
		errors.As(err, &invalid), errors.As(err, &alert), errors.As(err, &record),
		errors.Is(err, podcertificates.ErrNoCA):
		return false
	}
	return true
}

func (f *forwarder) origin(pod capturePod) string {
	scheme := f.scheme
	if scheme == "" {
		scheme = "https"
	}
	if f.address != "" {
		return scheme + "://" + f.address
	}
	return scheme + "://" + net.JoinHostPort(pod.IP, strconv.Itoa(f.port))
}

// cancellingBody cancels the request's context when the caller closes
// the body, so the context does not outlive the request.
type cancellingBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancellingBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

// idleReader ends a body that has sent nothing for after. The silence
// counts from the last byte read or, before the first byte, from the
// time given to newIdleReader. serveTap gives the end of the begin
// offset, so the timeout cannot fire while the container discards.
//
// A read on a silent connection blocks inside the transport, so Read
// alone cannot end it. The timer that watch starts cancels the request,
// and the blocked read then returns.
type idleReader struct {
	from  io.Reader
	after time.Duration

	// Tests replace now to move the clock.
	now func() time.Time

	mu    sync.Mutex
	last  time.Time
	timer *time.Timer
	fired bool
}

func newIdleReader(from io.Reader, after time.Duration, started time.Time) *idleReader {
	return &idleReader{from: from, after: after, now: time.Now, last: started}
}

// watch starts a timer that calls stop, the cancel function of the
// request, when the body has been silent for r.after.
func (r *idleReader) watch(stop func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.timer = time.AfterFunc(r.after, func() { r.expire(stop) })
	r.rearm()
}

// expire calls stop when the body is still silent. A byte can arrive
// after the timer fires and before expire takes the lock, so expire
// checks the silence again and resets the timer when it is too short.
func (r *idleReader) expire(stop func()) {
	r.mu.Lock()
	if r.now().Sub(r.last) < r.after {
		r.rearm()
		r.mu.Unlock()
		return
	}
	r.fired = true
	r.mu.Unlock()
	stop()
}

// rearm sets the timer to fire when the current silence reaches
// r.after. The caller holds r.mu.
func (r *idleReader) rearm() {
	if r.timer == nil {
		return
	}
	remaining := r.after - r.now().Sub(r.last)
	if remaining < 0 {
		remaining = 0
	}
	r.timer.Reset(remaining)
}

func (r *idleReader) stopWatching() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
}

// Read reads from the body. When it reads no bytes after the timer
// fired, or after a silence longer than r.after, it returns an error
// that names the timeout in place of the body's error.
func (r *idleReader) Read(into []byte) (int, error) {
	read, err := r.from.Read(into)
	r.mu.Lock()
	defer r.mu.Unlock()
	if read > 0 {
		r.last = r.now()
		r.rearm()
		return read, err
	}
	if r.fired || r.now().Sub(r.last) > r.after {
		return read, fmt.Errorf("the capture container sent nothing for %s", r.after)
	}
	return read, err
}
