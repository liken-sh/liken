package mounts

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// socketFor is short, because the name of a Unix socket has at most 107 bytes.
func socketFor(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "m")
	check(t, err, nil)
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "mounts.sock")
}

func TestTheSocketOfTheAgent(t *testing.T) {
	path := socketFor(t)
	c := NewClientAt(path)
	_, err := c.Mount(t.Context(), request)
	check(t, errors.Is(err, os.ErrNotExist), true) // The agent did not start yet.
	listener, err := net.Listen("unix", path)
	check(t, err, nil)
	server := &http.Server{Handler: Handler(agent{})}
	defer server.Close()
	go server.Serve(listener)
	m, err := c.Mount(t.Context(), request)
	check(t, err, nil)
	check(t, m, answer)
}

// TestAnotherServerAnswers has something else behind the socket, or an agent of
// another release.
func TestAnotherServerAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		code             int
	}{
		{"a redirect", "", "HTTP 307 without a reason", http.StatusTemporaryRedirect},
		{"a page", "404 page not found", "HTTP 404 without a reason", http.StatusNotFound},
		{"an error without a reason", `{"message":"no"}`, "HTTP 503 without a reason", http.StatusServiceUnavailable},
		{"no directory", `{"databaseUID":"db-1"}`, "omitted databaseUID or directory", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClientAt("")
			c.http.Transport = apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, io.LimitReader(r.Body, maxBody))
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.code)
				io.WriteString(w, tc.body)
			})).Client().Transport
			_, err := c.Mount(t.Context(), request)
			check(t, err != nil && strings.Contains(err.Error(), tc.want), true)
		})
	}
}
