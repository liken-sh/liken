package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// programFile is the variable that turns the test binary into a program.
const programFile = "AGENT_TEST_PROGRAM"

// program is one that uses the copy through another build of SQLite. It is a
// process of its own, because POSIX locks belong to a process: when the agent
// closed the file in the same one, the program would lose its locks.
type program struct {
	m    *machine
	mu   sync.Mutex
	in   io.Writer
	out  *bufio.Reader
	kill func()
}

type programCommand struct {
	Set  string `json:",omitempty"` // the ID of a play
	SQL  string `json:",omitempty"`
	Args []any
}

type edits struct{ Site, From, Through int64 }

type programResult struct {
	Edits edits
	Row   string // the first value of the first row
	Error string
}

func (m *machine) open() *program {
	t := m.w.t
	t.Helper()
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), programFile+"="+filepath.Join(m.copyDir(), "database.sqlite"), "GOMAXPROCS=1")
	c.Stderr = os.Stderr
	in, err := c.StdinPipe()
	check(t, err)
	out, err := c.StdoutPipe()
	check(t, err)
	check(t, c.Start())
	p := &program{m: m, in: in, out: bufio.NewReader(out), kill: sync.OnceFunc(func() { c.Process.Kill(); c.Wait() })}
	m.w.root.Cleanup(p.kill)
	return p
}

func (p *program) run(c programCommand) (r programResult, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := json.NewEncoder(p.in).Encode(c); err != nil {
		return r, err
	}
	line, err := p.out.ReadBytes('\n')
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return r, err
	}
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

func (p *program) trySet(id string, position int) (edits, error) {
	r, err := p.run(programCommand{Set: id, Args: []any{position}})
	return r.Edits, err
}

func (p *program) set(id string, position int) edits {
	p.m.w.t.Helper()
	e, err := p.trySet(id, position)
	check(p.m.w.t, err)
	return e
}

func (p *program) exec(query string, args ...any) error {
	_, err := p.run(programCommand{SQL: query, Args: args})
	return err
}

func (p *program) number(query string, args ...any) int {
	n := -1
	r, _ := p.run(programCommand{SQL: query, Args: args})
	fmt.Sscan(r.Row, &n)
	return n
}

func (p *program) position(id string) int {
	return p.number("SELECT position FROM plays WHERE id = ?", id)
}

func (p *program) sees(id string, position int) {
	p.m.w.t.Helper()
	eventually(p.m.w.t, fmt.Sprintf("%s has %s = %d", p.m.name, id, position), func() bool { return p.position(id) == position })
}

func serveProgram(path string) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)")
	if err != nil {
		panic(err)
	}
	db.SetMaxOpenConns(1)
	in := json.NewDecoder(os.Stdin)
	for {
		var c programCommand
		if in.Decode(&c) != nil {
			return
		}
		var r programResult
		switch {
		case c.Set != "":
			r.Edits, err = setPlay(db, c.Set, c.Args[0])
		case !strings.HasPrefix(c.SQL, "SELECT"):
			_, err = db.Exec(c.SQL, c.Args...)
		default:
			err = db.QueryRow(c.SQL, c.Args...).Scan(&r.Row)
			if errors.Is(err, sql.ErrNoRows) {
				err = nil
			}
		}
		if err != nil {
			r.Error = err.Error()
		}
		json.NewEncoder(os.Stdout).Encode(r)
	}
}

// setPlay writes a row as the manual says, and reads what a wait needs.
func setPlay(db *sql.DB, id string, position any) (e edits, err error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return e, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return e, err
	}
	defer conn.ExecContext(ctx, "ROLLBACK") // It does nothing after the commit.
	if err := conn.QueryRowContext(ctx, "SELECT site, seq FROM liken_state").Scan(&e.Site, &e.From); err != nil {
		return e, err
	}
	if _, err := conn.ExecContext(ctx, "INSERT INTO plays(id, position) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position", id, position); err != nil {
		return e, err
	}
	if err := conn.QueryRowContext(ctx, "SELECT seq FROM liken_state").Scan(&e.Through); err != nil {
		return e, err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return e, err
}
