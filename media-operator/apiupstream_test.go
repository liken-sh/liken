package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// testClock is a clock that a test advances by hand.
type testClock struct {
	mutex sync.Mutex
	now   time.Time
}

func (c *testClock) read() time.Time {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.now
}

func (c *testClock) advance(by time.Duration) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.now = c.now.Add(by)
}

// copyingFFmpeg writes a stand-in ffmpeg that copies the display
// upstream's input to its output and discards the audio input.
func copyingFFmpeg(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\ncat <&4 > /dev/null &\ncat <&3\nwait\n"
	mustSucceed(t, os.WriteFile(path, []byte(script), 0o755))
	return path
}

// An upstream that sends headers at once and then streams for longer
// than the header deadline is not cut off, and an upstream that sends
// headers late gets a 504.
func TestTheHeaderDeadlineBoundsOnlyTheWaitForHeaders(t *testing.T) {
	t.Run("a stream that outlives the bound", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			fixture := newAPIFixture(t)
			fixture.display.body = []byte("frame")
			fixture.display.chunks = 6
			fixture.display.afterChunk = func() { time.Sleep(5 * time.Second) }
			began := time.Now()

			stream, fault := fixture.server.upstream.open(t.Context(), upstreamDisplay, fixture.display.url+"/capture", upstreamHeaderTimeout)
			if fault != nil {
				t.Fatalf("opening the display capture: %+v", fault)
			}
			defer stream.close()
			body, err := io.ReadAll(stream.body)
			mustSucceed(t, err)
			mustMatch(t, string(body), "frameframeframeframeframeframe")
			mustMatch(t, time.Since(began), 30*time.Second)
		})
	})

	t.Run("headers that arrive after the bound", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			fixture := newAPIFixture(t)
			fixture.display.headersReady = time.After(upstreamHeaderTimeout + time.Second)

			recorder := fixture.get(playerPathFor("media.mp4"))

			mustMatch(t, recorder.Code, http.StatusGatewayTimeout)
			document := problemOf(t, recorder)
			mustMatch(t, document.Type, aboutBlank)
			mustMatch(t, document.Detail, "the upstream sent no headers within 10s")
		})
	})
}

// The listener sets a deadline for reading request headers and none for
// the response, so a capture streams for as long as the caller reads.
// An idle connection closes, so a client handshakes again after a pause.
func TestThisApiBoundsTheRequestHeadersAndNotTheResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newAPIFixture(t)

		listener := fixture.server.listener()

		mustMatch(t, listener.ReadHeaderTimeout, serverReadHeaderTimeout)
		mustMatch(t, listener.WriteTimeout, time.Duration(0))
		mustMatch(t, listener.IdleTimeout, serverIdleTimeout)
		mustMatch(t, listener.ReadTimeout, time.Duration(0))
	})
}

func TestUnavailableCaptureUsesTheTitleAndADefaultRetry(t *testing.T) {
	r := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {problemContentType}}, Body: io.NopCloser(strings.NewReader(`{"title":"Waiting for the screen"}`))}
	fault := relayFault(r, "https://display.example")
	mustMatch(t, fault.status, http.StatusServiceUnavailable)
	mustMatch(t, fault.retryAfter, retryAfterSeconds)
	mustMatch(t, fault.detail, "Waiting for the screen")
}

func TestInvalidProblemIsABadGateway(t *testing.T) {
	r := &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": {problemContentType}}, Body: io.NopCloser(strings.NewReader("bad json"))}
	fault := relayFault(r, "https://display.example")
	mustMatch(t, fault.status, http.StatusBadGateway)
	mustMatch(t, fault.detail, "bad json")
}

func TestCaptureRejectsInvalidUpstreamsBeforeDialing(t *testing.T) {
	for _, tc := range []struct {
		target string
		status int
	}{
		{"://missing", http.StatusBadGateway},
		{"https://missing.example", http.StatusServiceUnavailable},
	} {
		t.Run(tc.target, func(t *testing.T) {
			stream, fault := (&upstreamClient{}).open(t.Context(), "absent", tc.target, time.Second)
			mustMatch(t, stream == nil, true)
			mustMatch(t, fault.status, tc.status)
			mustMatch(t, fault.upstream, tc.target)
		})
	}
}
