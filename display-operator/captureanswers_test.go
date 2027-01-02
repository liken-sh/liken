package main

// The answers that a client of the API gets, from the request to the
// node's screen and back. Each file in testdata/capture/answers/ has a
// screen, a request, what the capture server answers to the API, and
// what the API answers to its client. The tests of the capture server
// read the same files.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// answerCase is one file of testdata/capture/answers/.
type answerCase struct {
	// Compositor is the screen that the capture server finds, and it is
	// absent when no compositor serves the socket.
	Compositor *answerCompositor `json:"compositor,omitempty"`
	// Encoder is a shell script in place of ffmpeg, and it is empty when
	// the program is missing.
	Encoder string `json:"encoder"`
	// During is the URL of a capture that runs at the time of the request.
	During string `json:"during,omitempty"`
	Method string `json:"method"`
	URL    string `json:"url"`
	// Server is absent when the API answers alone.
	Server *serverAnswer `json:"server,omitempty"`
	Answer publicAnswer  `json:"answer"`
	// Metrics has the series of the capture server that are not 0.
	Metrics []string `json:"metrics,omitempty"`
}

type answerCompositor struct {
	Connector string        `json:"connector"`
	Scale     uint32        `json:"scale"`
	Width     int           `json:"width"`
	Height    int           `json:"height"`
	Refresh   uint32        `json:"refreshMillihertz"`
	Format    string        `json:"fourcc"`
	Replies   []answerReply `json:"replies,omitempty"`
}

// answerReply is what the compositor does on a capture request: complete,
// retry, failed, or close.
type answerReply struct {
	Event   string `json:"event"`
	Message string `json:"message,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Seed    byte   `json:"seed,omitempty"`
}

// serverAnswer is the hop between the API and the capture server. Body
// is the JSON of a failure or of a screen, and Bytes is that of a
// capture.
type serverAnswer struct {
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Request     json.RawMessage `json:"request,omitempty"`
	Status      int             `json:"status"`
	ContentType string          `json:"contentType"`
	Body        json.RawMessage `json:"body,omitempty"`
	Bytes       []byte          `json:"bytes,omitempty"`
	Truncated   bool            `json:"truncated,omitempty"`
}

type publicAnswer struct {
	Status    int                 `json:"status"`
	Headers   map[string][]string `json:"headers"`
	Body      json.RawMessage     `json:"body,omitempty"`
	Bytes     []byte              `json:"bytes,omitempty"`
	Truncated bool                `json:"truncated,omitempty"`
}

// answerCases reads the files, by name.
func answerCases(t *testing.T) map[string]answerCase {
	t.Helper()
	files, err := filepath.Glob("testdata/capture/answers/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("finding the answers: %v, %d files", err, len(files))
	}
	cases := map[string]answerCase{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var read answerCase
		if err := json.Unmarshal(data, &read); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		cases[strings.TrimSuffix(filepath.Base(file), ".json")] = read
	}
	return cases
}

// What differs from one run to the next: the request's id, the times,
// and the directory of the test.
var answerNoise = []struct {
	found *regexp.Regexp
	named string
}{
	{regexp.MustCompile(`#[0-9a-f]{8}"`), `#<id>"`},
	{regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d[:-]\d\d[:-]\d\dZ`), "<time>"},
	{regexp.MustCompile(`/[^ "]*/wayland-capture`), "<socket>"},
}

func withoutNoise(text string) string {
	for _, noise := range answerNoise {
		text = noise.found.ReplaceAllString(text, noise.named)
	}
	return text
}

// ask sends the request of a case to the API as its client does.
func (c answerCase) ask(t *testing.T, api *httptest.Server) publicAnswer {
	t.Helper()
	request, err := http.NewRequest(c.Method, api.URL+c.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer a-caller-token")
	resp, err := api.Client().Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", c.Method, c.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	answer := publicAnswer{Status: resp.StatusCode, Headers: map[string][]string{}, Truncated: err != nil}
	for name, values := range resp.Header {
		if name == "Date" {
			continue
		}
		for _, value := range values {
			answer.Headers[name] = append(answer.Headers[name], withoutNoise(value))
		}
	}
	// The length of a document follows the length of the directory in it.
	delete(answer.Headers, "Content-Length")
	if strings.Contains(resp.Header.Get("Content-Type"), "json") {
		answer.Body = json.RawMessage(withoutNoise(string(data)))
	} else {
		answer.Bytes = data
	}
	return answer
}

// captureSeries are the series of the capture server that are not 0. The
// seconds and the frames of a clip depend on the clock.
func captureSeries(scrape string) []string {
	var series []string
	for line := range strings.Lines(scrape) {
		line = strings.TrimSpace(line)
		counted := strings.HasPrefix(line, "display_capture_") || strings.HasPrefix(line, "display_captures_")
		timed := strings.HasPrefix(line, "display_capture_seconds_total") ||
			strings.HasPrefix(line, "display_capture_frames_total") && !strings.Contains(line, "image/")
		if counted && !timed && !strings.HasSuffix(line, " 0") {
			series = append(series, line)
		}
	}
	slices.Sort(series)
	return series
}

var replyEvents = map[string]uint16{
	"complete": westonCaptureComplete, "retry": westonCaptureRetry, "failed": westonCaptureFailed, "close": westonCloses,
}

// The API makes each public answer from the one of the capture server.
func TestThePublicAnswers(t *testing.T) {
	for name, row := range answerCases(t) {
		t.Run(name, func(t *testing.T) {
			sidecar := newSidecarFixture(t)
			sidecar.respondWith(row.replay(t))
			api := httptest.NewServer(newTestAPI(t, newAnswerCluster(t), sidecar))
			defer api.Close()

			row.compare(t, row.ask(t, api))

			if (row.Server != nil) != (sidecar.called() == 1) {
				t.Errorf("the API called the capture server %d times", sidecar.called())
			}
		})
	}
}

// newAnswerCluster has the screens of the files. HDMI-A-5 is wide and
// fast.
func newAnswerCluster(t *testing.T) *testCluster {
	t.Helper()
	cluster := newTestCluster(t)
	cluster.screens["HDMI-A-5"] = Display{
		Metadata: DisplayMeta{Name: "HDMI-A-5"},
		Status:   DisplayStatus{Node: "node-1", Connector: "HDMI-A-5", Mode: &DisplayMode{Kernel: "3840x1600@120"}},
	}
	return cluster
}

// replay answers as the capture server does, and checks the request.
func (c answerCase) replay(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c.Server == nil {
			t.Errorf("the API asked the capture server for %s", r.URL.Path)
			return
		}
		if r.Method != c.Server.Method || r.URL.Path != c.Server.Path {
			t.Errorf("the API sent %s %s, want %s %s", r.Method, r.URL.Path, c.Server.Method, c.Server.Path)
		}
		sent, _ := io.ReadAll(r.Body)
		if !sameJSON(sent, c.Server.Request) {
			t.Errorf("the API sent %s, want %s", sent, c.Server.Request)
		}
		w.Header().Set("Content-Type", c.Server.ContentType)
		w.WriteHeader(c.Server.Status)
		_, _ = w.Write(c.Server.Body)
		_, _ = w.Write(c.Server.Bytes)
		if c.Server.Truncated {
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
	}
}

// compare checks the answer that a client got.
func (c answerCase) compare(t *testing.T, got publicAnswer) {
	t.Helper()
	want := c.Answer
	if got.Status != want.Status || got.Truncated != want.Truncated {
		t.Errorf("the status is %d, truncated %t, want %d, %t", got.Status, got.Truncated, want.Status, want.Truncated)
	}
	if !reflect.DeepEqual(got.Headers, want.Headers) {
		t.Errorf("the headers are\n%v, want\n%v", got.Headers, want.Headers)
	}
	if !sameJSON(got.Body, want.Body) {
		t.Errorf("the document is\n%s, want\n%s", got.Body, want.Body)
	}
	if !bytes.Equal(got.Bytes, want.Bytes) {
		t.Errorf("the body is %q, want %q", got.Bytes, want.Bytes)
	}
}

// sameJSON compares two documents. An empty one equals an empty one.
func sameJSON(one, other []byte) bool {
	if len(one) == 0 || len(other) == 0 {
		return len(one) == len(other)
	}
	var left, right any
	return json.Unmarshal(one, &left) == nil && json.Unmarshal(other, &right) == nil && reflect.DeepEqual(left, right)
}

// Each public request becomes the request of its file.
func TestTheRequestsToTheCaptureServer(t *testing.T) {
	files, err := filepath.Glob("testdata/capture/requests/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("finding the requests: %v, %d files", err, len(files))
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var row struct {
				URL     string          `json:"url"`
				Accept  string          `json:"accept"`
				Request json.RawMessage `json:"request"`
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &row); err != nil {
				t.Fatal(err)
			}
			address, err := url.Parse(row.URL)
			if err != nil {
				t.Fatal(err)
			}
			route, name, _ := matchRoute(address.Path)
			mediaType, f := (&apiServer{}).selectType(route, name, row.Accept)
			if f != nil {
				t.Fatal(f)
			}
			chosen, f := parseSelection(address.RawQuery, mediaType)
			if f != nil {
				t.Fatal(f)
			}

			got, err := json.Marshal(newCaptureRequest("DP-1", mediaType, chosen))

			if err != nil || !sameJSON(got, row.Request) {
				t.Errorf("the request is %s, %v, want %s", got, err, row.Request)
			}
		})
	}
}

// socket starts the compositor of a case and returns its socket, which
// has nobody behind it when the case has no compositor.
func (c answerCase) socket(t *testing.T) string {
	t.Helper()
	if c.Compositor == nil {
		return filepath.Join(t.TempDir(), "wayland-capture")
	}
	var replies []captureReply
	for _, reply := range c.Compositor.Replies {
		replies = append(replies, captureReply{event: replyEvents[reply.Event], message: reply.Message,
			width: reply.Width, height: reply.Height, seed: reply.Seed})
	}
	format := c.Compositor.Format
	fourcc := uint32(format[0]) | uint32(format[1])<<8 | uint32(format[2])<<16 | uint32(format[3])<<24
	return startCaptureWeston(t, fourcc, []captureWestonOutput{{connector: c.Compositor.Connector, scale: c.Compositor.Scale,
		width: c.Compositor.Width, height: c.Compositor.Height, refresh: c.Compositor.Refresh}}, replies...).path
}

// encoder writes the stand-in for ffmpeg.
func (c answerCase) encoder(t *testing.T) string {
	t.Helper()
	if c.Encoder == "" {
		return "/nonexistent/ffmpeg"
	}
	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+c.Encoder+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
