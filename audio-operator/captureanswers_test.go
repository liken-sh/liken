package main

// The answers that a client of the API gets, from the request to the
// PipeWire graph of the node and back. Each file in
// testdata/capture/answers/ has the state of PipeWire, a request, what the
// capture server answers to the API, and what the API answers to its
// client. The tests of the capture server read the same files.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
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
	// PipeWire is running, unlinked when it runs without a session
	// manager and so makes no links, or down.
	PipeWire string `json:"pipewire"`
	// Encoder is a shell script in place of flac and opusenc, and it is
	// empty when the programs are missing.
	Encoder string `json:"encoder"`
	// During is the URL of taps that run at the time of the request.
	During []string `json:"during,omitempty"`
	Method string   `json:"method"`
	URL    string   `json:"url"`
	Accept string   `json:"accept,omitempty"`
	// Server is absent when the API answers alone.
	Server *serverAnswer `json:"server,omitempty"`
	Answer publicAnswer  `json:"answer"`
	// Metrics has the series of the capture server that are not 0.
	Metrics []string `json:"metrics,omitempty"`
}

// serverAnswer is the hop between the API and the capture server. Body
// is the JSON of a failure or of a format, and Bytes is that of a tap,
// less the zeros at its end.
type serverAnswer struct {
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Request     json.RawMessage `json:"request,omitempty"`
	Status      int             `json:"status"`
	ContentType string          `json:"contentType"`
	Body        json.RawMessage `json:"body,omitempty"`
	Bytes       []byte          `json:"bytes,omitempty"`
	Zeros       int             `json:"zeros,omitempty"`
	Truncated   bool            `json:"truncated,omitempty"`
}

type publicAnswer struct {
	Status    int                 `json:"status"`
	Headers   map[string][]string `json:"headers"`
	Body      json.RawMessage     `json:"body,omitempty"`
	Bytes     []byte              `json:"bytes,omitempty"`
	Zeros     int                 `json:"zeros,omitempty"`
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

// What differs from one run to the next: the request's id, the times, and
// the ids that PipeWire gives its nodes.
var answerNoise = []struct {
	found *regexp.Regexp
	named string
}{
	{regexp.MustCompile(`#[0-9a-f]{16}"`), `#<id>"`},
	{regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d[:-]?\d\d[:-]?\d\dZ`), "<time>"},
	{regexp.MustCompile(`the node \d+`), "the node <id>"},
}

func withoutNoise(text string) string {
	for _, noise := range answerNoise {
		text = noise.found.ReplaceAllString(text, noise.named)
	}
	return text
}

// The API answers each endpoint of the files with a node of
// testdata/capture/nodes.json, except for the cellar, whose node is gone.
func (h *apiHarness) addAnswerEndpoints() {
	h.addSink("kitchen", "node-1", "desk-dac")
	h.addSink("theater", "node-1", "theater")
	h.addSink("cellar", "node-1", "cellar-dac")
	h.addSource("desk", "node-1", "desk-mic")
	h.addSource("band", "node-1", "stage-box")
}

func (h *apiHarness) addSource(name, machine, pipewireNode string) {
	h.cluster.mu.Lock()
	defer h.cluster.mu.Unlock()
	h.cluster.sources[name] = Source{
		Metadata: EndpointMeta{Name: name, UID: "0e8cb6f5-64d3-4d4d-8d0f-1f5bb0a0b8a4"},
		Status: EndpointStatus{
			Node:           machine,
			NodeName:       pipewireNode,
			ConnectionType: "usb",
		},
	}
}

// ask sends the request of a case to the API as its client does.
func (c answerCase) ask(t *testing.T, harness *apiHarness) publicAnswer {
	t.Helper()
	headers := http.Header{}
	if c.Accept != "" {
		headers.Set("Accept", c.Accept)
	}
	response := harness.call(t, c.Method, c.URL, headers)
	data, err := io.ReadAll(response.Body)
	answer := publicAnswer{Status: response.StatusCode, Headers: map[string][]string{}, Truncated: err != nil}
	for name, values := range response.Header {
		if name == "Date" {
			continue
		}
		for _, value := range values {
			answer.Headers[name] = append(answer.Headers[name], withoutNoise(value))
		}
	}
	if strings.Contains(response.Header.Get("Content-Type"), "json") {
		answer.Body = json.RawMessage(withoutNoise(string(data)))
		// The length of a document follows the length of an id in it.
		delete(answer.Headers, "Content-Length")
	} else {
		answer.Bytes, answer.Zeros = withoutZeros(data)
	}
	return answer
}

// withoutZeros splits silence from the end of a body.
func withoutZeros(body []byte) ([]byte, int) {
	kept := bytes.TrimRight(body, "\x00")
	return kept, len(body) - len(kept)
}

// captureSeries are the series of the capture server that are not 0. The
// seconds depend on the clock.
func captureSeries(scrape string) []string {
	var series []string
	for line := range strings.Lines(scrape) {
		line = strings.TrimSpace(line)
		counted := strings.HasPrefix(line, "audio_capture_") || strings.HasPrefix(line, "audio_captures_")
		timed := strings.HasPrefix(line, "audio_capture_seconds_total") || strings.HasPrefix(line, "audio_capture_ready")
		if counted && !timed && !strings.HasSuffix(line, " 0") {
			series = append(series, line)
		}
	}
	slices.Sort(series)
	return series
}

// The API makes each public answer from the one of the capture server.
func TestThePublicAnswers(t *testing.T) {
	for name, row := range answerCases(t) {
		t.Run(name, func(t *testing.T) {
			harness := newAPIHarness(t)
			harness.addAnswerEndpoints()
			harness.container.answers(row.replay(t))

			row.compare(t, row.ask(t, harness))

			calls := len(harness.container.called())
			if want := row.Server != nil; want != (calls == 1) {
				t.Errorf("the API called the capture server %d times, want a call: %t", calls, want)
			}
		})
	}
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
		_, _ = w.Write(make([]byte, c.Server.Zeros))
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
	if !bytes.Equal(got.Bytes, want.Bytes) || got.Zeros != want.Zeros {
		t.Errorf("the body is %q and %d zeros, want %q and %d", got.Bytes, got.Zeros, want.Bytes, want.Zeros)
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

// requestCase is one file of testdata/capture/requests/.
type requestCase struct {
	URL     string          `json:"url"`
	Accept  string          `json:"accept,omitempty"`
	Request json.RawMessage `json:"request"`
}

// Each public request becomes the request of its file.
func TestTheRequestsToTheCaptureServer(t *testing.T) {
	files, err := filepath.Glob("testdata/capture/requests/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("finding the requests: %v, %d files", err, len(files))
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var row requestCase
			if err := json.Unmarshal(data, &row); err != nil {
				t.Fatal(err)
			}

			got := captureRequestOf(t, row.URL, row.Accept)

			if !sameJSON(got, row.Request) {
				t.Errorf("the request is %s, want %s", got, row.Request)
			}
		})
	}
}

// captureRequestOf returns the request for a tap of the node desk-dac.
func captureRequestOf(t *testing.T, target, accept string) []byte {
	t.Helper()
	address, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	route, _, found := matchRoute(address.Path)
	form, acceptable := negotiate(route, accept)
	if !found || !acceptable {
		t.Fatalf("%s is no route that serves %q", target, accept)
	}
	query, err := parseCaptureQuery(route, address.RawQuery)
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(newCaptureRequest(route.Resource, "desk-dac", form, query))
	if err != nil {
		t.Fatal(err)
	}
	return request
}
