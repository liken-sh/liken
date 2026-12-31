package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// answers is a recorder that gives every request the same answer.
type answers struct {
	status int
	body   string
}

func (a answers) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: a.status, Status: http.StatusText(a.status), Body: io.NopCloser(strings.NewReader(a.body))}, nil
}

func TestAnAnswerThatIsNoStateIsAFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		answer answers
		want   string
	}{
		{"another status", answers{http.StatusNotFound, ""}, "Not Found"},
		{"no JSON", answers{http.StatusOK, "<html>\n"}, "decoding"},
		{"an end", answers{http.StatusOK, ""}, "ended the stream"},
		{"a line without an end", answers{http.StatusOK, strings.Repeat("x", 2*maxLine)}, "too long"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				readers := &stateReaders{ctx: t.Context(), transport: c.answer, changed: func() {}, running: map[string]*stateReader{}, saved: map[string]savedAudio{}}
				readers.read("a", "pod", "10.0.0.1:8080", 1, false)
				time.Sleep(time.Minute)
				synctest.Wait()
				got := readers.read("a", "pod", "10.0.0.1:8080", 1, false)
				if got.failure == nil || !strings.Contains(got.failure.Error(), c.want) {
					t.Errorf("got the failure %v, want one that contains %q", got.failure, c.want)
				}
			})
		})
	}
}

// A new pod has its own state, so nothing of the last one stays.
func TestANewPodHasANewReader(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		recorders := startFakeRecorders(t)
		recorders.say(lineCapturing)
		readers := &stateReaders{ctx: t.Context(), transport: recorders, changed: func() {}, running: map[string]*stateReader{}, saved: map[string]savedAudio{}}
		readers.read("a", "first", "10.0.0.1:8080", 1, false)
		time.Sleep(time.Second)
		if got := readers.read("a", "first", "10.0.0.1:8080", 1, false); got.state == nil || !got.state.Capturing {
			t.Errorf("the first pod's state is %+v, want capturing", got.state)
		}
		if got := readers.read("a", "second", "10.0.0.2:8080", 1, false); got.state != nil {
			t.Errorf("the second pod's state is %+v before it answered, want none", got.state)
		}
		readers.keepOnly(nil)
	})
}
