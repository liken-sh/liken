package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	keeperMount = "/database"
	// keeperPort has the answer to the probe. A probe that starts this program
	// every few seconds would cost more than all the rest at idle.
	keeperPort = 8080
)

// keep holds the mount of the pod for its entire life.
func keep(ctx context.Context, listener net.Listener) error {
	return serveHTTP(ctx, listener, readiness(probeKeeper))
}

// askLimit is longer than any of the questions takes by itself.
const askLimit = 5 * time.Second

// readiness answers the probe of a container at /ready. Every pod of the cluster
// can reach that port. So one question runs at a time, and everybody who asks
// meanwhile gets its answer. Many requests then take no connection to the copy
// away from the programs.
func readiness(ready func(context.Context) error) http.Handler {
	type question struct {
		done chan struct{}
		err  error
	}
	var mu sync.Mutex
	var running *question
	ask := func(ctx context.Context) *question {
		mu.Lock()
		defer mu.Unlock()
		if running == nil {
			q := &question{done: make(chan struct{})}
			running = q
			go func() {
				// The one who asked first can leave before the others.
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askLimit)
				defer cancel()
				q.err = ready(ctx)
				mu.Lock()
				running = nil
				mu.Unlock()
				close(q.done)
			}()
		}
		return running
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		q := ask(r.Context())
		select {
		case <-q.done:
			if q.err != nil {
				http.Error(w, q.err.Error(), http.StatusServiceUnavailable)
			}
		case <-r.Context().Done():
			// A client that closed only its own side still reads, and without this
			// it would read 200.
			http.Error(w, "the request ended before the answer", http.StatusServiceUnavailable)
		}
	})
	return mux
}

func probeKeeper(ctx context.Context) error {
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "unix", keeperMount+"/notify.sock")
	if err != nil {
		return fmt.Errorf("connecting to the copy: %w", err)
	}
	defer conn.Close()
	return keeperReady(conn)
}

func keeperReady(conn net.Conn) error {
	// Bound both directions even when a busy agent keeps publishing changes.
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, "{\"ready\":{\"caughtUp\":true}}\n"); err != nil {
		return fmt.Errorf("asking whether the copy is ready: %w", err)
	}
	reader := bufio.NewReaderSize(conn, 64<<10)
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return errors.New("copy readiness reply too long")
		}
		if err != nil {
			return fmt.Errorf("reading the copy's readiness: %w", err)
		}
		var reply struct {
			Changed *int64 `json:"changed"`
			Ready   *bool  `json:"ready"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(line, &reply); err != nil {
			return fmt.Errorf("decoding the copy's readiness: %w", err)
		}
		// Every subscriber gets the counter on connection, even a probe.
		if reply.Changed != nil {
			continue
		}
		if reply.Ready == nil {
			return errors.New("copy readiness reply is missing ready")
		}
		if *reply.Ready {
			return nil
		}
		return fmt.Errorf("copy is not ready, %s: %s", reply.Reason, reply.Message)
	}
}
