package main

import (
	"context"
	"crypto/rand"
	"database/sql"

	"errors"
	"fmt"

	"log"
	"net"
	"net/http"
	"os"
	"strconv"

	"sync"
	"time"

	"modernc.org/sqlite"
)

type writer struct {
	node, account string
	db, reader    *sql.DB
	f             follower
	mu            sync.Mutex
	paused        bool
	pending       chan struct{}
	client        *http.Client
}

func (w *writer) record(e entry) error {
	e.Node = w.node
	return post(w.client, w.account+"/record", e)
}
func (w *writer) wait(e entry) error {
	c, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	// A partition must not prevent later local edits.
	answer, err := waitReply(c, e, 8*time.Second)
	if err != nil {
		return err
	}
	if err = w.record(answer); err != nil {
		log.Fatal(err)
	}
	return nil
}

func (w *writer) write(key, value string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	e, err := edit(ctx, w.db, key, value, w.record)
	if err != nil {
		return err
	}
	// A missing agent must not stall SQLite. Bound the number of
	// outstanding requests even at high rates during a partition.
	select {
	case w.pending <- struct{}{}:
		go func() {
			defer func() { <-w.pending }()
			if err := w.wait(e); err != nil {
				log.Printf("waiting for %d: %v", e.Row.N, err)
			}
		}()
	default:
	}
	return nil
}

func (w *writer) generate(rate int, conflicts bool) {
	prefix := fmt.Sprintf("%s-%x", w.node, makeID())
	// Rate is the offered transaction rate, independent of notifications.
	ticks := time.NewTicker(time.Second / time.Duration(rate))
	defer ticks.Stop()
	for i := 0; ; i++ {
		<-ticks.C
		w.mu.Lock()
		if w.paused {
			w.mu.Unlock()
			continue
		}
		key := fmt.Sprintf("%s-%d", prefix, i/6)
		if conflicts && i%6 >= 3 {
			key = fmt.Sprintf("hot-%d", (i/6)%8)
		}
		value := fmt.Sprintf("%s-%d", prefix, i)
		if i%3 == 2 && i%12 != 2 {
			value = ""
		}
		err := w.write(key, value)
		w.mu.Unlock()
		if err == nil || errors.Is(err, sql.ErrNoRows) {
			continue
		}
		var se *sqlite.Error
		if errors.As(err, &se) {
			switch se.Code() & 255 {
			case 13:
				if err = w.record(entry{Kind: "full"}); err != nil {
					log.Fatal(err)
				}
				continue
			case 5, 6:
				log.Print(err)
				if err = w.record(entry{Kind: "refused"}); err != nil {
					log.Fatal(err)
				}
				continue
			}
			// The pod starts again after any other error of SQLite.
			_ = w.record(entry{Kind: "refused"})
		}
		log.Fatal(err)
	}
}

func makeID() []byte { var id [8]byte; rand.Read(id[:]); return id[:] }

func writeRows() error {
	rate, err := strconv.Atoi(os.Getenv("RATE"))
	if err != nil || rate < 1 || rate > 100 {
		return errors.New("RATE must be 1 to 100")
	}
	w := &writer{node: os.Getenv("NODE"), account: os.Getenv("ACCOUNT"), client: &http.Client{Timeout: 5 * time.Second}, pending: make(chan struct{}, 12)}
	w.f.changed = make(chan struct{})
	w.db, err = openDatabase(true)
	if err != nil {
		return err
	}
	defer w.db.Close()
	w.reader, err = openDatabase(false)
	if err != nil {
		return err
	}
	defer w.reader.Close()
	l, err := net.Listen("tcp4", control)
	if err != nil {
		return err
	}
	go w.f.follow(w.reader)
	go w.generate(rate, os.Getenv("CONFLICTS") != "false")
	return serve(l, w)
}
