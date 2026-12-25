package mounts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

type agent struct {
	err     error
	block   bool
	stopped chan struct{}
}

var request = MountRequest{"example", "data", "pod-1", 15}
var answer = MountResponse{DatabaseUID: "db-1", Directory: "/var/lib/sqlite-operator/copies/db-1"}

func (a agent) Mount(ctx context.Context, r MountRequest) (MountResponse, error) {
	if r != request {
		return MountResponse{}, errors.New("wrong mount")
	}
	if a.block {
		<-ctx.Done()
		close(a.stopped)
		return MountResponse{}, ctx.Err()
	}
	return answer, a.err
}

func (a agent) Release(ctx context.Context, r ReleaseRequest) (ReleaseResponse, error) {
	if r != (ReleaseRequest{"db-1", 42}) {
		return ReleaseResponse{}, errors.New("wrong release")
	}
	return ReleaseResponse{Unsent: 7}, a.err
}

func check[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAgent(t *testing.T) {
	c := &Client{http: apiservertest.Start(t, Handler(agent{})).Client()}
	m, err := c.Mount(t.Context(), request)
	check(t, err, nil)
	check(t, m, answer)
	r, err := c.Release(t.Context(), ReleaseRequest{"db-1", 42})
	check(t, err, nil)
	check(t, r.Unsent, 7)
}

func TestWire(t *testing.T) {
	for _, tc := range []struct {
		path, body, want string
		code             int
	}{
		{"/v1/mount", `{"namespace":"example","database":"data","podUID":"pod-1","waitForDataSeconds":15}`, `{"databaseUID":"db-1","directory":"/var/lib/sqlite-operator/copies/db-1"}`, 200},
		{"/v1/release", `{"databaseUID":"db-1","waitSeconds":42}`, `{"unsent":7}`, 200},
		{"/v1/mount", strings.Repeat(" ", maxBody+1) + "{}", "Unavailable", 413},
		{"/v1/release", `{"databaseUID":"db-1","waitSeconds":241}`, "Unavailable", 400},
		{"/v1/release", `{"databaseUID":"db-1","waitSeconds":-1}`, "Unavailable", 400},
		{"/v1/release", `{"databaseUID":"db-1","waitSeconds":42}{}`, "Unavailable", 400},
		{"/v1/mount", `{"namespace":"example","database":"data","podUID":"pod-1","waitForDataSeconds":9223372036854775807}`, "Unavailable", 400},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			Handler(agent{}).ServeHTTP(w, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
			check(t, w.Code, tc.code)
			check(t, strings.Contains(w.Body.String(), tc.want), true)
		})
	}
}

func TestReasonSurvivesHTTP(t *testing.T) {
	for _, reason := range []string{NoSuchDatabase, BeingDeleted, SchemaNotAccepted, CopyDamaged, StillFilling, Unavailable} {
		t.Run(reason, func(t *testing.T) {
			problem := &Error{reason, "cannot mount"}
			c := &Client{http: apiservertest.Start(t, Handler(agent{err: problem})).Client()}
			_, err := c.Mount(t.Context(), request)
			var got *Error
			check(t, errors.As(err, &got), true)
			check(t, *got, *problem)
		})
	}
}

func TestCancellationReachesAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stopped := make(chan struct{})
		c := &Client{http: apiservertest.Start(t, Handler(agent{block: true, stopped: stopped})).Client()}
		// The kubelet gives up before the requested data wait ends.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := c.Mount(ctx, request)
		check(t, errors.Is(err, context.DeadlineExceeded), true)
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("agent still waiting")
		}
	})
}

func TestBadReply(t *testing.T) {
	for _, body := range []string{strings.Repeat(" ", maxBody+1) + `{"unsent":0}`, `{}`, `{"unsent":-1}`, `null`} {
		t.Run("bad", func(t *testing.T) {
			c := &Client{http: apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, io.LimitReader(r.Body, maxBody))
				io.WriteString(w, body)
			})).Client()}
			_, err := c.Release(t.Context(), ReleaseRequest{"db-1", 42})
			check(t, err != nil, true)
		})
	}
}

func TestLongErrorKeepsReason(t *testing.T) {
	c := &Client{http: apiservertest.Start(t, Handler(agent{err: &Error{CopyDamaged, strings.Repeat("x", maxBody)}})).Client()}
	_, err := c.Mount(t.Context(), request)
	var got *Error
	check(t, errors.As(err, &got), true)
	check(t, got.Reason, CopyDamaged)
}

func TestClientDeadlineWithoutCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Client{http: apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, io.LimitReader(r.Body, maxBody))
			<-r.Context().Done()
		})).Client()}
		start := time.Now()
		_, err := c.Release(t.Context(), ReleaseRequest{"db-1", 42})
		check(t, errors.Is(err, context.DeadlineExceeded), true)
		check(t, time.Since(start), 42*time.Second+overhead)
	})
}
