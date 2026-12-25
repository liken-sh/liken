package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitIgnoresChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, agent := net.Pipe()
		defer client.Close()
		defer agent.Close()
		done := make(chan string, 1)
		go func() {
			r := bufio.NewScanner(agent)
			r.Buffer(nil, maxLine)
			r.Scan()
			done <- r.Text()
			_, _ = agent.Write([]byte("{\"changed\":4,\"site\":\"9\"}\n{\"durable\":4,\"overwritten\":[{\"table\":\"edits\",\"key\":[\"a\"]}]}\n"))
		}()
		e, err := waitReply(client, entry{From: 3, Row: row{Site: 9, N: 4}}, 8*time.Second)
		must(t, err)
		if e.Durable != 4 || len(e.Overwritten) != 1 || e.Kind != "ack" {
			t.Fatal(e)
		}
		// Bound the fake peer too if a request was never sent.
		select {
		case l := <-done:
			if strings.TrimSpace(l) != `{"wait":{"site":"9","from":3,"through":4}}` {
				t.Fatal(l)
			}
		case <-time.After(time.Second):
			t.Fatal("no wait request")
		}
	})
}

func TestCatchUp(t *testing.T) {
	for _, c := range []struct{ name, answer, want string }{
		{"caught up", `{"id":"lab","caughtUp":true}`, ""},
		{"refused", `{"id":"lab","error":{"reason":"CopyClosed","message":"The copy closed"}}`, "CopyClosed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, agent := net.Pipe()
			defer client.Close()
			defer agent.Close()
			asked := make(chan string, 1)
			go func() {
				r := bufio.NewScanner(agent)
				r.Scan()
				asked <- r.Text()
				_, _ = agent.Write([]byte("{\"changed\":4,\"site\":\"9\"}\n" + c.answer + "\n"))
			}()
			err := catchUp(t.Context(), client)
			if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Error(err)
			}
			if got := <-asked; got != `{"id":"lab","catchUp":{}}` {
				t.Error(got)
			}
		})
	}
}

func TestCatchUpEndsAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, agent := net.Pipe()
		defer agent.Close()
		go func() { _, _ = io.Copy(io.Discard, agent) }()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := catchUp(ctx, client); !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
	})
}

func TestSilentAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, agent := net.Pipe()
		defer client.Close()
		defer agent.Close()
		_, err := waitReply(client, entry{}, 8*time.Second)
		if err == nil {
			t.Fatal("wait succeeded without a reply")
		}
	})
}
