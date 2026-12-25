package main

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/peers"
	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// says sends a message as the agent of this node.
func (m *machine) says(to string, message []byte) {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" can send to "+to, func() bool { return m.agent.Load().mesh.Send(to, peers.Message{Body: message}) })
}

func (m *machine) counts(metric string) {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" has the metric "+metric, func() bool { return strings.Contains(m.scrape(), "\n"+metric+" ") })
}

// TestAPeerOfAnotherRelease has an agent whose messages the other one cannot
// read. The links and the copies of the two go on.
func TestAPeerOfAnotherRelease(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	a.notify().durable(a.set("before", 1))
	ours := mustUID(databaseUID)
	hello := replica.Message{Body: replica.Hello{Protocol: replica.Protocol + 1}}.Encode()
	for _, tc := range []struct {
		name, metric string
		message      []byte
	}{
		{"too short", `sqlite_messages_dropped_total{reason="Invalid"}`, []byte("short")},
		{"another Database", `sqlite_messages_dropped_total{reason="NoCopy"}`, envelope(mustUID(otherUID), hello)},
		{"a copy with another protocol", `sqlite_messages_dropped_total{reason="OtherProtocol"}`, envelope(ours, hello)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.says(a.name, tc.message)
			a.counts(tc.metric)
		})
	}
	b.says(a.name, envelope(ours, []byte("no message")))
	eventually(t, "the second one is dropped too", func() bool {
		return strings.Contains(a.scrape(), `sqlite_messages_dropped_total{reason="Invalid"} 2`)
	})

	for _, tc := range []struct{ name, metric, greeting string }{
		{"another protocol", `sqlite_peer_refused_total{reason="OtherProtocol"}`, `{"protocol":99}`},
		{"no greeting", `sqlite_peer_refused_total{reason="InvalidGreeting"}`, `hello`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.says(a.name, envelope(uid{}, []byte(tc.greeting)))
			a.counts(tc.metric)
			asks := a.notify()
			asks.wait(a.set(tc.name, 2))
			asks.staysOpen("a does not speak with b")
			b.stop()
			b.start() // of the release of a
			asks.isDurable()
			b.sees(tc.name, 2)
		})
	}
}
