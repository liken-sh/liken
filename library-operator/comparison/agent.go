package main

// agent.go is the copy of the Database that each side has. The store of
// sqlite-operator makes the file with its triggers, as the agent does on a
// node, and a fake of the agent answers on notify.sock. There is no other
// node, so a wait for the other copies ends as soon as the file has the edits.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	_ "modernc.org/sqlite"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

type agent struct {
	store    *store.Store
	db       *sql.DB
	server   *notifytest.Server
	listener net.Listener
	stop     context.CancelFunc
	running  sync.WaitGroup
}

// startAgent opens the file in dir, or makes it from the schema.
func startAgent(ctx context.Context, dir, schema string) (*agent, error) {
	text, err := os.ReadFile(schema)
	if err != nil {
		return nil, err
	}
	read, err := store.ReadSchema(ctx, string(text))
	if err != nil {
		return nil, err
	}
	if err := keepSite(filepath.Join(dir, "database.sqlite")); err != nil {
		return nil, err
	}
	a := &agent{}
	if a.store, err = store.Open(ctx, store.Options{Dir: dir, Schema: read, BootID: "00000000-0000-4000-8000-000000000001"}); err != nil {
		return nil, fmt.Errorf("opening the store: %w", err)
	}
	if a.db, err = sql.Open("sqlite", "file:"+filepath.Join(dir, "database.sqlite")+"?mode=ro&_pragma=busy_timeout(30000)"); err != nil {
		return nil, err
	}
	a.server = notifytest.NewFor(a.state)
	// The address of a socket has at most 107 bytes, and the directory of a run
	// can be longer, so the address goes through the open directory.
	opened, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	_ = os.Remove(filepath.Join(dir, "notify.sock"))
	if a.listener, err = net.Listen("unix", fmt.Sprintf("/proc/self/fd/%d/notify.sock", opened.Fd())); err != nil {
		return nil, err
	}
	running, stop := context.WithCancel(ctx)
	a.stop = stop
	commits, err := a.store.Watch(running)
	if err != nil {
		return nil, err
	}
	a.running.Go(func() {
		for range commits {
			a.server.Changed()
		}
	})
	a.running.Go(func() {
		for {
			conn, err := a.listener.Accept()
			if err != nil {
				return
			}
			a.running.Go(func() { a.bridge(running, conn) })
		}
	})
	return a, nil
}

// keepSite lets a copy of a saved state go on as the copy of the Database that
// it was. The store finds by the inode that a file is a restored one, and then
// the phases of the Job in the state would refuse to go on.
func keepSite(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE liken_copy SET inode = ?`, int64(info.Sys().(*syscall.Stat_t).Ino))
	return errors.Join(err, db.Close())
}

func (a *agent) state() notify.State {
	state, err := notify.ReadState(context.Background(), a.db)
	if err != nil {
		panic(fmt.Sprintf("the file of the comparison can't be read: %v", err))
	}
	return state
}

// bridge joins a connection of a program with one of the fake, which has no
// socket of its own.
func (a *agent) bridge(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	far, err := a.server.Dial(ctx)
	if err != nil {
		return
	}
	defer far.Close()
	over := context.AfterFunc(ctx, func() { conn.Close(); far.Close() })
	defer over()
	go func() {
		_, _ = io.Copy(far, conn)
		if half, held := far.(interface{ CloseWrite() error }); held {
			_ = half.CloseWrite()
		}
	}()
	_, _ = io.Copy(conn, far)
}

func (a *agent) close() error {
	a.stop()
	_ = a.listener.Close()
	a.server.Stop()
	a.running.Wait()
	_ = a.db.Close()
	return a.store.Close()
}
