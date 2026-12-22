// Package clienttest is a fake sky server for the tests of its clients.
//
// The fake listens on no socket. Its connections are pipes in memory, so a
// test can run in a testing/synctest bubble, whose clock stops at a real
// socket.
//
// Without a script, the fake gives the answers in the directory answers/,
// whatever the question's fields are. The tests of the real server ask it
// the questions in those files and fail when it gives other answers. So the
// default answers are answers of the real server, with their times moved by
// whole days to the question's time. Answers returns them, for a test that
// needs a small change to one:
//
//	server := clienttest.Start(t)
//	server.OnNight(func(q client.NightQuestion) (client.NightAnswer, error) {
//		night := clienttest.Answers(q.Time).Night
//		night.Moon.IlluminatedFraction = 0.02
//		return night, nil
//	})
//	sky := server.Client()
package clienttest

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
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

	"github.com/liken-sh/liken/celestial/sky/client"
)

// Server is a fake sky server.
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
	s.OnPosition(func(q client.PositionQuestion) (client.PositionAnswer, error) { return Answers(q.Time).Position, nil })
	s.OnBody(func(q client.BodyQuestion) (client.BodyAnswer, error) { return Answers(q.Time).Body, nil })
	s.OnNight(func(q client.NightQuestion) (client.NightAnswer, error) { return Answers(q.Time).Night, nil })
	// An answer has as many targets as the question, so the default one
	// repeats its targets.
	s.OnRise(func(q client.RiseQuestion) (client.RiseAnswer, error) {
		answer := Answers(q.Time).Rise
		targets := answer.Targets
		answer.Targets = nil
		for i := range q.Positions {
			answer.Targets = append(answer.Targets, targets[i%len(targets)])
		}
		return answer, nil
	})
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

// OnPosition scripts the answer to each position question.
func (s *Server) OnPosition(answer func(client.PositionQuestion) (client.PositionAnswer, error)) {
	on(s, "/position", answer)
}

// OnBody scripts the answer to each body question.
func (s *Server) OnBody(answer func(client.BodyQuestion) (client.BodyAnswer, error)) {
	on(s, "/body", answer)
}

// OnRise scripts the answer to each rise question.
func (s *Server) OnRise(answer func(client.RiseQuestion) (client.RiseAnswer, error)) {
	on(s, "/rise", answer)
}

// OnNight scripts the answer to each night question.
func (s *Server) OnNight(answer func(client.NightQuestion) (client.NightAnswer, error)) {
	on(s, "/night", answer)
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

// nullTimes writes a time that isn't there as null, as the server does.
var nullTimes = jsonv2.WithMarshalers(jsonv2.MarshalToFunc(func(encoder *jsontext.Encoder, at time.Time) error {
	if at.IsZero() {
		return encoder.WriteToken(jsontext.Null)
	}
	return errors.ErrUnsupported
}))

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
	switch {
	case r.URL.Path == "/ready":
		fmt.Fprintln(w, "ready")
		return
	case script == nil:
		http.Error(w, "there is no such question", http.StatusNotFound)
		return
	}
	answer, err := script(question)
	var refused refusal
	switch {
	case errors.As(err, &refused):
		http.Error(w, refused.Error(), http.StatusBadRequest)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = jsonv2.MarshalWrite(w, answer, nullTimes)
	}
}
