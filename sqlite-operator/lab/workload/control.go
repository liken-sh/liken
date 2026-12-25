package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const control = "127.0.0.1:19552"

func (w *writer) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	// The writer goes on while the copy catches up.
	if r.URL.Path == "/catchup" {
		if err := catchUpNow(r.Context()); err != nil {
			http.Error(rw, err.Error(), 504)
			return
		}
		rw.WriteHeader(204)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	switch r.URL.Path {
	case "/pause":
		w.paused = true
	case "/resume":
		w.paused = false
	case "/conflict":
		err = w.write("partition", w.node)
	case "/drain":
		// Hold off new writes and acquire every wait slot. No partial
		// account line or late acknowledgement can race the checker.
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		for range cap(w.pending) {
			select {
			case w.pending <- struct{}{}:
			case <-ctx.Done():
				http.Error(rw, "waits did not finish", 504)
				return
			}
		}
		for range cap(w.pending) {
			<-w.pending
		}
	case "/end":
		w.paused = true
		err = w.write("end-"+strings.TrimPrefix(w.node, "node-"), w.node)
	case "/marker":
		var e entry
		e, err = edit(r.Context(), w.db, "marker", "sqlite-lab-bit-marker-314159", w.record)
		// A node that is cut off gets no durable answer.
		if err == nil && r.URL.Query().Get("wait") != "no" {
			err = w.wait(e)
		}
	case "/early":
		// All in one request, because the agent computes the checksums of these
		// rows within a second.
		n, _ := strconv.Atoi(r.URL.Query().Get("rows"))
		if n < 1 || n > 100 {
			http.Error(rw, "need 1 to 100 rows", 400)
			return
		}
		for i := 1; i <= n && err == nil; i++ {
			var e entry
			if e, err = edit(r.Context(), w.db, fmt.Sprintf("early-%d", i), fmt.Sprintf(earlyValue, i), w.record); err == nil {
				err = w.wait(e)
			}
		}
		if err == nil {
			err = checkpoint(r.Context(), w.db)
		}
	case "/checkpoint":
		err = checkpoint(r.Context(), w.db)
	case "/dump":
		n, _ := strconv.Atoi(r.URL.Query().Get("nodes"))
		if n < 2 || n > 5 {
			http.Error(rw, "need two to five nodes", 400)
			return
		}
		var s snapshot
		if err = catchUpNow(r.Context()); err == nil {
			s, err = w.f.dump(r.Context(), w.reader, n)
		}
		if err == nil {
			s.Node = w.node
			json.NewEncoder(rw).Encode(s)
			return
		}
	default:
		http.NotFound(rw, r)
		return
	}
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	rw.WriteHeader(204)
}

const earlyValue = "sqlite-lab-early-%d-314159"

// checkpoint moves the whole log into the database, and leaves an empty log.
func checkpoint(ctx context.Context, db *sql.DB) error {
	var busy, frames, saved int
	err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &saved)
	if err == nil && busy != 0 {
		err = errors.New("WAL checkpoint busy")
	}
	return err
}

// earlyRows counts the rows of /early in a file, and those of them that have no
// checksum yet. The file must have no log.
func earlyRows(path string) (rows, unsealed int, err error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	err = db.QueryRow("SELECT count(*), coalesce(sum(liken_sealed = 0), 0) FROM liken_sync_edits WHERE id GLOB 'early-*'").Scan(&rows, &unsealed)
	return rows, unsealed, err
}

func command(name string) error {
	c := &http.Client{Timeout: 260 * time.Second}
	resp, err := c.Post("http://"+control+"/"+name, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s: %s %s", name, resp.Status, b)
	}
	_, err = io.Copy(os.Stdout, io.LimitReader(resp.Body, 32<<20))
	return err
}
