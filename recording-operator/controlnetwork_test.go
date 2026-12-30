package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// fakeNetwork is the connection between control and the API server. While
// it fails, no request arrives, and each one ends with the same error.
type fakeNetwork struct {
	mu     sync.Mutex
	server *apiservertest.Server
	err    error
	// oneWay carries each write to the API server and loses its answer.
	oneWay bool
	// stuck holds each write back until its sender gives up.
	stuck bool
	// writes has each request that changes something and that arrived, such as
	// "PATCH songs/harbor".
	writes []string
	// asked has the kinds that control asked for.
	asked map[string]bool
}

// reach leads to another API server from now on.
func (n *fakeNetwork) reach(server *apiservertest.Server) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.server = server
}

func (n *fakeNetwork) loseAnswers(lose bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.oneWay = lose
}

func (n *fakeNetwork) holdWrites(hold bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stuck = hold
}

func (n *fakeNetwork) fail(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.err = err
}

func (n *fakeNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	err, oneWay, stuck, server := n.err, n.oneWay, n.stuck, n.server
	n.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if stuck && r.Method != http.MethodGet {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	resource, _, name, _ := splitPath(r.URL.Path)
	n.mu.Lock()
	if n.asked == nil {
		n.asked = map[string]bool{}
	}
	n.asked[resource] = true
	if r.Method != http.MethodGet {
		n.writes = append(n.writes, strings.TrimSuffix(r.Method+" "+resource+"/"+name, "/"))
	}
	n.mu.Unlock()
	response, err := server.RoundTrip(r)
	if err == nil && oneWay && r.Method != http.MethodGet {
		_ = response.Body.Close()
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return response, err
}

// The informer has the tests for each way in which an API server can be
// silent. This one has the reason why control needs them: without
// UnreadyOnWatchError, the screen would show Ready while somebody records.
func TestTheScreenKnowsThatTheAPIServerIsSilent(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"no answer to the connection", context.DeadlineExceeded},
		{"connections that end at once", io.EOF},
		{"connections that are reset", syscall.ECONNRESET},
		{"refused connections", syscall.ECONNREFUSED},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t)
				r.network.fail(c.err)
				// This ends the open watches, as the kernel does when nobody
				// answers the pings.
				r.api.server.SetDown(true)
				r.api.server.SetDown(false)
				// The informer waits up to 1.6 seconds before it asks again,
				// and 3 seconds for the answer.
				wait(2 * second)
				for range 5 {
					wait(3 * second)
					r.expectPicture(t, stateUnknown, messageNoAPIServer)
				}
				wait(time.Minute)
				r.expectPicture(t, stateUnknown, messageNoAPIServer)
				r.network.fail(nil)
				wait(time.Minute)
				r.expectPicture(t, stateReady)
			})
		})
	}
}
