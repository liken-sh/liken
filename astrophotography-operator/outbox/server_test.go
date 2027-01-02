package outbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
	"github.com/liken-sh/liken/celestial/plate-solver/client/clienttest"
)

func serve(s *Server, method, path string, body []byte) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(body)))
	return w
}

func extractRequest(t *testing.T, request ExtractRequest) []byte {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encoding the extract request: %v", err)
	}
	return body
}

// The log says so when no star has a width, because a 0 would read as a
// perfect focus.
func TestAnExtractionReturnsTheStarsAndLogsOneLine(t *testing.T) {
	width := 4.266
	cases := []struct {
		name string
		fwhm *float64
		want string
	}{
		{"stars with a width", &width, "with a median FWHM of 4.27 pixels"},
		{"stars without a width", nil, "none with a width"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPod(t)
			p.solver.OnStars(func(platesolver.StarsQuestion) (platesolver.StarsAnswer, error) {
				answer := clienttest.Answers().Stars
				answer.MedianFWHM = c.fwhm
				return answer, nil
			})
			var logs bytes.Buffer
			reply := serve(NewServer(p.extractor, &logs), http.MethodPost, PathExtract, extractRequest(t, ExtractRequest{Frame: centeringFrame}))
			var response ExtractResponse
			if err := json.Unmarshal(reply.Body.Bytes(), &response); err != nil || response.Found != 20 || !reflect.DeepEqual(response.MedianFWHM, c.fwhm) {
				t.Errorf("the extraction returned %d %.200s, want 20 stars and the width of plate-solver", reply.Code, reply.Body)
			}
			if !strings.Contains(logs.String(), "found 20 stars in "+centeringFrame) || !strings.Contains(logs.String(), c.want) {
				t.Errorf("the log is %q, want the stars, the frame, and %q", logs.String(), c.want)
			}
		})
	}
}

// The outbox response leaves out centering frames and files that are
// not frames.
func TestTheOutboxResponseListsOnlyTheTargetsFrames(t *testing.T) {
	p := newPod(t)
	for _, path := range []string{
		"east-main/east-tonight/m42/M42_0002.fits",
		"east-main/east-tonight/m42/Red/M42_0001.fits",
		"east-main/east-tonight/_centering/0f3a.fits",
		"east-main/stray.fits",
		"east-main/east-tonight/m42/notes.txt",
	} {
		p.put(t, path)
	}
	reply := serve(NewServer(p.extractor, io.Discard), http.MethodGet, PathOutbox, nil)
	var response ContentsResponse
	if err := json.Unmarshal(reply.Body.Bytes(), &response); err != nil {
		t.Fatalf("parsing the outbox response: %v", err)
	}
	want := []string{"east-main/east-tonight/m42/M42_0002.fits", "east-main/east-tonight/m42/Red/M42_0001.fits"}
	if !slices.Equal(response.Frames, want) || response.FreeBytes <= 0 {
		t.Errorf("the outbox response is %+v, want frames %q and free bytes above zero", response, want)
	}
}

func TestAnEmptyOutboxReturnsAnEmptyListAndNotNull(t *testing.T) {
	p := newPod(t)
	reply := serve(NewServer(p.extractor, io.Discard), http.MethodGet, PathOutbox, nil)
	if !strings.Contains(reply.Body.String(), `"frames":[]`) {
		t.Errorf("the outbox response is %s, want an empty frames list", reply.Body)
	}
}

// A DELETE refuses a FRAMEID that is a path or a pattern.
func TestADeleteRemovesOnlyThatCenteringFrame(t *testing.T) {
	p := newPod(t)
	p.put(t, centeringFrame)
	p.put(t, "east-main/east-tonight/_centering/1b2c.fits")
	s := NewServer(p.extractor, io.Discard)
	cases := []struct {
		path   string
		status int
	}{
		{PathCentering + "0f3a", http.StatusNoContent},
		{PathCentering + "0f3a", http.StatusNotFound},
		{PathCentering + "..", http.StatusBadRequest},
		{PathCentering + "../_centering/1b2c", http.StatusBadRequest},
		{PathCentering + ".", http.StatusBadRequest},
		{PathCentering + "*", http.StatusBadRequest},
		{PathCentering, http.StatusBadRequest},
	}
	for _, c := range cases {
		if reply := serve(s, http.MethodDelete, c.path, nil); reply.Code != c.status {
			t.Errorf("DELETE %s returned %d, want %d", c.path, reply.Code, c.status)
		}
	}
	if _, err := os.Stat(filepath.Join(p.extractor.Outbox, "east-main/east-tonight/_centering/1b2c.fits")); err != nil {
		t.Errorf("the other centering frame is not readable after the delete: %v", err)
	}
}

// The operator tries again after a 503, and after no other status.
func TestEachFailedRequestReturnsAnErrorStatusAndAReason(t *testing.T) {
	p := newPod(t)
	p.put(t, centeringFrame)
	frame := extractRequest(t, ExtractRequest{Frame: centeringFrame})
	scripted := func(failure error) Extractor {
		pod := newPod(t)
		pod.solver.OnStars(func(platesolver.StarsQuestion) (platesolver.StarsAnswer, error) {
			return platesolver.StarsAnswer{}, failure
		})
		return pod.extractor
	}
	gone := p.extractor
	gone.Outbox = filepath.Join(t.TempDir(), "gone")
	cases := []struct {
		name   string
		e      Extractor
		method string
		path   string
		body   []byte
		status int
	}{
		{"a GET of the extraction", p.extractor, http.MethodGet, PathExtract, nil, http.StatusMethodNotAllowed},
		{"a POST of the outbox", p.extractor, http.MethodPost, PathOutbox, nil, http.StatusMethodNotAllowed},
		{"another path", p.extractor, http.MethodGet, "/", nil, http.StatusNotFound},
		{"a body that is not JSON", p.extractor, http.MethodPost, PathExtract, []byte("{"), http.StatusBadRequest},
		{"a path that is no frame", p.extractor, http.MethodPost, PathExtract, extractRequest(t, ExtractRequest{Frame: "../secret"}), http.StatusBadRequest},
		{"a frame that plate-solver refuses", scripted(clienttest.Refuse("frame: it does not exist")), http.MethodPost, PathExtract, frame, http.StatusBadRequest},
		{"a frame that is not complete", scripted(clienttest.Unfinished("frame: the file is truncated")), http.MethodPost, PathExtract, frame, http.StatusServiceUnavailable},
		{"a plate-solver that fails", scripted(errors.New("killed")), http.MethodPost, PathExtract, frame, http.StatusServiceUnavailable},
		{"an outbox that is not mounted", gone, http.MethodGet, PathOutbox, nil, http.StatusInternalServerError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reply := serve(NewServer(c.e, io.Discard), c.method, c.path, c.body)
			if reply.Code != c.status || strings.TrimSpace(reply.Body.String()) == "" {
				t.Errorf("the response is %d %q, want %d with a reason in the body", reply.Code, reply.Body, c.status)
			}
		})
	}
}
