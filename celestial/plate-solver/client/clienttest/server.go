// Package clienttest is a fake plate-solver server for the tests of its clients.
//
// The fake listens on no socket. Its connections are pipes in memory, so a
// test can run in a testing/synctest bubble, whose clock stops at a real
// socket.
//
// Without a script, the fake gives the answers in the directory answers/,
// whatever the question's fields are. The tests of the real server ask it
// the questions in those files and fail when it gives other answers. So the
// default answers are answers of the real server. Answers returns them, for
// a test that needs a small change to one:
//
//	server := clienttest.Start(t)
//	server.OnSolve(func(client.SolveQuestion) (client.SolveAnswer, error) {
//		return clienttest.Unsolved("no stars of the catalog match"), nil
//	})
//	solver := server.Client()
package clienttest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/celestial/plate-solver/client"
)

// Server is a fake plate-solver server.
type Server struct {
	mu       sync.Mutex
	listener *pipeListener
	serving  *http.Server
	delay    time.Duration
	scripts  map[string]script
}

// script answers a question from its JSON.
type script func(question []byte) (any, error)

// Start serves the default answers until the test ends.
func Start(t testing.TB) *Server {
	s := &Server{scripts: map[string]script{}}
	answers := Answers()
	s.OnReady(func() (client.ReadyAnswer, error) { return answers.Ready, nil })
	s.OnStars(func(client.StarsQuestion) (client.StarsAnswer, error) { return answers.Stars, nil })
	s.OnSolve(func(client.SolveQuestion) (client.SolveAnswer, error) { return answers.Solve, nil })
	s.SetDown(false)
	t.Cleanup(func() { s.SetDown(true) })
	return s
}

// Client returns a client of the fake.
func (s *Server) Client() *client.Client { return client.New(s.Dial) }

// Dial opens a connection to the fake. It fails while the fake is down, as
// a dial to a socket fails when nothing listens on it.
func (s *Server) Dial(ctx context.Context) (net.Conn, error) {
	s.mu.Lock()
	listener := s.listener
	s.mu.Unlock()
	refused := &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	if listener == nil {
		return nil, refused
	}
	near, far := net.Pipe()
	select {
	case listener.accepted <- far:
		return near, nil
	case <-listener.closed:
		return nil, refused
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SetDown takes the fake down, or brings it back up. Going down ends every
// open connection, as the end of the server's process does.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if down == (s.serving == nil) {
		return
	}
	if down {
		_ = s.serving.Close()
		s.serving, s.listener = nil, nil
		return
	}
	listener, serving := newPipeListener(), &http.Server{Handler: http.HandlerFunc(s.answer)}
	s.listener, s.serving = listener, serving
	go func() { _ = serving.Serve(listener) }()
}

// SetDelay makes the fake wait before each answer. The wait ends early when
// the client goes away.
func (s *Server) SetDelay(delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay = delay
}

// Refuse returns an error that a script returns to refuse a question, as
// the server refuses one that is wrong. Any other error of a script is a
// failure of the server.
func Refuse(format string, args ...any) error {
	return refusal(fmt.Sprintf(format, args...))
}

type refusal string

func (r refusal) Error() string { return string(r) }

// Unfinished returns an error that a script of OnStars returns for a frame
// that another program still writes.
func Unfinished(format string, args ...any) error {
	return unfinished(fmt.Sprintf(format, args...))
}

type unfinished string

func (u unfinished) Error() string { return string(u) }

// Unsolved returns the answer to a solve that matches nothing. Set its
// LimitReached for a search that ran out of time.
func Unsolved(reason string) client.SolveAnswer { return client.SolveAnswer{Reason: reason} }

// OnReady scripts what the fake answers from.
func (s *Server) OnReady(answer func() (client.ReadyAnswer, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts["/ready"] = func([]byte) (any, error) { return answer() }
}

// OnStars scripts the answer to each stars question.
func (s *Server) OnStars(answer func(client.StarsQuestion) (client.StarsAnswer, error)) {
	on(s, "/stars", answer)
}

// OnSolve scripts the answer to each solve question.
func (s *Server) OnSolve(answer func(client.SolveQuestion) (client.SolveAnswer, error)) {
	on(s, "/solve", answer)
}

func on[Question, Answer any](s *Server, path string, answer func(Question) (Answer, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts[path] = func(text []byte) (any, error) {
		var question Question
		if err := json.Unmarshal(text, &question); err != nil {
			return nil, Refuse("the question is not JSON: %v", err)
		}
		return answer(question)
	}
}

// answer serves one request, with the statuses of the real server.
func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	delay, script := s.delay, s.scripts[r.URL.Path]
	s.mu.Unlock()
	question, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	select {
	case <-time.After(delay):
	case <-r.Context().Done():
		return
	}
	if script == nil {
		http.Error(w, "there is no such question", http.StatusNotFound)
		return
	}
	answer, err := script(question)
	var refused refusal
	var partial unfinished
	switch {
	case errors.As(err, &partial):
		http.Error(w, partial.Error(), http.StatusConflict)
	case errors.As(err, &refused):
		http.Error(w, refused.Error(), http.StatusBadRequest)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer)
	}
}
