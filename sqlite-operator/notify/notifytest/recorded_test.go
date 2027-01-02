package notifytest_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net"
	"os"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

var update = flag.Bool("update", false, "write the recorded file again")

// The Rust client in client/ has a fake agent of its own for the tests of Rust
// programs. That fake runs these conversations, and has to give the same lines.
const recordedLines = "../../client/clienttest/testdata/conversations.json"

// step is one event of a conversation, and the lines that the program gets
// because of it.
type step struct {
	Do    string   `json:"do"`
	Line  string   `json:"line,omitempty"`
	N     int64    `json:"n,omitempty"`
	Table string   `json:"table,omitempty"`
	Key   []string `json:"key,omitempty"`
	Hears []string `json:"hears"`
}

type conversation struct {
	Name  string `json:"name"`
	Steps []step `json:"steps"`
}

type recording struct {
	// The requests of the Go client, byte for byte.
	Wait          string         `json:"wait"`
	CatchUp       string         `json:"catchUp"`
	Conversations []conversation `json:"conversations"`
}

const site = "5077331094372291473"

func wait(from, through string) step {
	return step{Do: "send", Line: `{"wait":{"site":"` + site + `","from":` + from + `,"through":` + through + `}}`}
}

func conversations() []conversation {
	catchUp := step{Do: "send", Line: `{"catchUp":{}}`}
	lost := step{Do: "overwrite", N: 2, Table: "plays", Key: []string{"film-1"}}
	return []conversation{
		{"a wait for edits", []step{{Do: "commit", N: 3}, wait("0", "3")}},
		{"a wait for everything", []step{{Do: "commit", N: 3}, wait("3", "3")}},
		{"a request with an id", []step{{Do: "send", Line: `{"id":"a","catchUp":{}}`}}},
		{"too few nodes for a while", []step{{Do: "commit", N: 1}, {Do: "hold"}, wait("0", "1"), catchUp, {Do: "release"}}},
		{"a row that lost", []step{{Do: "commit", N: 3}, lost, lost, wait("0", "3"), wait("2", "3")}},
		{"a row that lost and has no name", []step{{Do: "commit", N: 3}, {Do: "overwrite", N: 1}, wait("0", "3")}},
		{"another site during a wait", []step{{Do: "commit", N: 1}, {Do: "hold"}, wait("0", "1"), catchUp, {Do: "changeSite"}, {Do: "release"}, wait("0", "1")}},
		{"counters that the copy does not have", []step{{Do: "commit", N: 1}, wait("0", "2"), wait("1", "0")}},
		{"a site that is no number", []step{{Do: "send", Line: `{"wait":{"site":"x","from":0,"through":1}}`}}},
		{"rows that were damaged", []step{
			{Do: "commit", N: 2}, {Do: "changeSite"}, {Do: "doubt", Table: "plays", Key: []string{"film-1"}}, {Do: "doubt"},
			{Do: "send", Line: `{"wait":{"site":"5077331094372291476","from":2,"through":2}}`},
			{Do: "settle"},
			{Do: "send", Line: `{"wait":{"site":"5077331094372291476","from":2,"through":2}}`},
			{Do: "send", Line: `{"wait":{"site":"5077331094372291476","from":4,"through":4}}`}}},
		{"a request that the agent does not know", []step{{Do: "send", Line: `{"hello":{}}`}}},
	}
}

func TestTheRecordedConversations(t *testing.T) {
	made := recording{Wait: request(t, func(ctx context.Context, c *notify.Client) error {
		return c.Wait(ctx, notify.Edits{Site: 5077331094372291473, From: 41, Through: 42})
	}), CatchUp: request(t, func(ctx context.Context, c *notify.Client) error { return c.CatchUp(ctx) })}
	for _, each := range conversations() {
		synctest.Test(t, func(t *testing.T) { converse(t, each.Steps) })
		made.Conversations = append(made.Conversations, each)
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(made); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(recordedLines, text.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(recordedLines)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(held, text.Bytes()) {
		t.Errorf("%s has other lines than the fake: run go test ./notify/notifytest -update, and change the fake in client/clienttest", recordedLines)
	}
}

// converse runs the steps on one connection and notes what it hears. The first
// line, which comes with the connection, belongs to the first step.
func converse(t *testing.T, steps []step) {
	server := notifytest.New()
	conn, err := server.Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 100)
	go func() {
		in := bufio.NewScanner(conn)
		for in.Scan() {
			lines <- in.Text()
		}
	}()
	synctest.Wait()
	for at := range steps {
		run(t, server, conn, steps[at])
		synctest.Wait()
		steps[at].Hears = []string{}
		for len(lines) > 0 {
			steps[at].Hears = append(steps[at].Hears, <-lines)
		}
	}
	conn.Close()
	server.Stop()
}

func run(t *testing.T, server *notifytest.Server, conn net.Conn, step step) {
	row := notify.Row{Table: step.Table, Key: step.Key}
	switch step.Do {
	case "send":
		if _, err := conn.Write([]byte(step.Line + "\n")); err != nil {
			t.Error(err)
		}
	case "commit":
		server.Commit(int(step.N))
	case "overwrite":
		server.Overwrite(step.N, row)
	case "doubt":
		server.Doubt(row)
	case "settle":
		server.Settle()
	case "changeSite":
		server.ChangeSite()
	case "hold":
		server.Hold()
	case "release":
		server.Release()
	default:
		t.Errorf("there is no step %q", step.Do)
	}
}

// request returns the line that the client sends for a call.
func request(t *testing.T, call func(context.Context, *notify.Client) error) string {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	line := make(chan string, 1)
	client := notify.NewWithDial(func(context.Context) (net.Conn, error) {
		near, far := net.Pipe()
		go func() {
			text, _ := bufio.NewReader(far).ReadString('\n')
			line <- text
			cancel()
		}()
		return near, nil
	})
	if err := call(ctx, client); err == nil {
		t.Error("the call got an answer that nobody gave")
	}
	return <-line
}
