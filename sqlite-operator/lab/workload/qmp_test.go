package main

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
)

// monitor answers each command with the next line.
func monitor(t *testing.T, answers ...string) net.Conn {
	t.Helper()
	here, there := net.Pipe()
	t.Cleanup(func() { here.Close() })
	go func() {
		defer there.Close()
		fmt.Fprintln(there, `{"QMP": {"version": {}}}`)
		commands := bufio.NewScanner(there)
		for _, answer := range answers {
			if !commands.Scan() {
				return
			}
			fmt.Fprintln(there, answer)
		}
	}()
	return here
}

func TestQMPSkipsEvents(t *testing.T) {
	conn := monitor(t, `{"return": {}}`, `{"event": "RESUME"}`+"\n"+`{"return": {}}`)
	if err := converse(conn, []string{`{"execute":"cont"}`}); err != nil {
		t.Fatal(err)
	}
}

func TestQMPReportsARefusal(t *testing.T) {
	conn := monitor(t, `{"return": {}}`, `{"error": {"desc": "no such node"}}`)
	err := converse(conn, []string{`{"execute":"blockdev-del"}`, `{"execute":"cont"}`})
	if err == nil || !strings.Contains(err.Error(), "no such node") {
		t.Fatalf("got %v", err)
	}
}
