package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestKeeperReady(t *testing.T) {
	for _, tc := range []struct{ name, reply, want string }{
		{"ready", "{\"changed\":42,\"site\":\"s\"}\n{\"ready\":true}\n", ""},
		{"filling", "{\"ready\":false,\"reason\":\"StillFilling\",\"message\":\"Waiting for a peer\"}\n", "StillFilling: Waiting for a peer"},
		{"malformed", "{}\n", "missing ready"},
		{"truncated", "{\"ready\":true}", "EOF"},
		{"large", strings.Repeat("a", 65537) + "\n", "too long"},
		{"stalled", "", "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, server := net.Pipe()
				defer client.Close()
				go func() {
					defer server.Close()
					server.SetDeadline(time.Now().Add(10 * time.Second))
					line, _ := bufio.NewReaderSize(server, 256).ReadSlice('\n')
					if string(line) != "{\"ready\":{\"caughtUp\":true}}\n" {
						t.Errorf("got request %q", line)
					}
					io.WriteString(server, tc.reply)
					if tc.reply == "" {
						io.CopyN(io.Discard, server, 1)
					}
				}()
				err := keeperReady(client)
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("ready returned %v, want %q", err, tc.want)
				}
			})
		})
	}
}

func TestKeeperStopsOnTermination(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- keep(ctx, listener) }()
	reply, err := http.Get("http://" + listener.Addr().String() + "/ready")
	check(t, err)
	defer reply.Body.Close()
	equal(t, reply.StatusCode, http.StatusServiceUnavailable) // It has no copy here.
	stop()
	check(t, <-done)
}

// TestManyProbesAskOnce has a port that any pod of the cluster can reach.
func TestManyProbesAskOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int64
		handler := readiness(func(ctx context.Context) error {
			asked.Add(1)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				return errors.New("the copy fills")
			}
		})
		get := func(ctx context.Context) *httptest.ResponseRecorder {
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, httptest.NewRequestWithContext(ctx, "GET", "/ready", nil))
			return reply
		}
		left, leave := context.WithCancel(t.Context())
		first := make(chan int, 1)
		go func() { first <- get(left).Code }()
		synctest.Wait()
		leave()
		equal(t, <-first, http.StatusServiceUnavailable) // It does not wait for the answer.
		var all sync.WaitGroup
		for range 1000 {
			all.Go(func() {
				reply := get(t.Context())
				if reply.Code != http.StatusServiceUnavailable || !strings.Contains(reply.Body.String(), "the copy fills") {
					t.Errorf("got %d %q", reply.Code, reply.Body)
				}
			})
		}
		all.Wait()
		equal(t, asked.Load(), int64(1))
		equal(t, get(t.Context()).Code, http.StatusServiceUnavailable)
		equal(t, asked.Load(), int64(2))
	})
}
