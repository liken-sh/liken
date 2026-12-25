package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type conflict struct {
	Table string   `json:"table"`
	Key   []string `json:"key"`
}
type entry struct {
	Node, Kind  string
	Row, Parent row
	From        int64
	Durable     int64      `json:"durable,omitempty"`
	Overwritten []conflict `json:"overwritten"`
	Received    time.Time
	locked      time.Time // when the program got the lock of SQLite
}

const maxLine = 16 << 10
const maxEntries = 500000

func readAccount(path string) ([]entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > 256<<20 {
		return nil, errors.New("account exceeds 256 MiB")
	}
	var log []entry
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		if len(log) >= maxEntries {
			return nil, errors.New("account exceeds 500000 entries")
		}
		var e entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, err
		}
		log = append(log, e)
	}
	return log, sc.Err()
}

func post(c *http.Client, url string, e entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	res, err := c.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("recording %s: %s", e.Kind, res.Status)
	}
	return nil
}

// Waiters subscribe only to future events. A commit before a fault
// cannot prove that the writer kept running through it.
type account struct {
	path        string
	mu          sync.Mutex
	count, size int
	pending     map[chan entry]bool
}

func newAccount(path string) *account {
	return &account{path: path, pending: make(map[chan entry]bool)}
}

func (a *account) record(e entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.count >= maxEntries {
		return errors.New("account full")
	}
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	e.Received = time.Now()
	b, err := json.Marshal(e)
	if err != nil || len(b) >= maxLine-1 {
		return errors.New("invalid or oversized entry")
	}
	if a.size+len(b)+1 > 256<<20 {
		return errors.New("account exceeds 256 MiB")
	}
	a.size += len(b) + 1
	if _, err = f.Write(append(b, '\n')); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	a.count++
	for ch := range a.pending {
		select {
		case ch <- e:
		default:
			close(ch)
			delete(a.pending, ch)
		}
	}
	return nil
}

func (a *account) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/record":
		var e entry
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLine))
		if err != nil || json.Unmarshal(b, &e) != nil {
			http.Error(w, "invalid entry", 400)
			return
		}
		if err = a.record(e); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(204)
	case "/await":
		a.await(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (e entry) matches(kind string) bool {
	switch kind {
	case "extra":
		return e.Kind == "commit" && e.Row.Extra == 1
	case "insert":
		return e.Kind == "commit" && e.Parent.Key == "" && strings.HasPrefix(e.Row.Key, "node-")
	default:
		return kind == e.Kind
	}
}

func (a *account) await(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	seconds, err := strconv.Atoi(q.Get("seconds"))
	if err != nil || seconds < 1 || seconds > 900 {
		http.Error(w, "seconds must be 1 to 900", 400)
		return
	}
	ch := make(chan entry, 128)
	a.mu.Lock()
	a.pending[ch] = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.pending, ch); a.mu.Unlock() }()
	// A stalled guest must fail even when its peers keep posting.
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(seconds)*time.Second)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			http.Error(w, "event deadline expired", 408)
			return
		case e, ok := <-ch:
			if !ok {
				http.Error(w, "event queue overflow", 503)
				return
			}
			if (q.Get("node") == "" || q.Get("node") == e.Node) && e.matches(q.Get("kind")) {
				json.NewEncoder(w).Encode(e)
				return
			}
		}
	}
}
