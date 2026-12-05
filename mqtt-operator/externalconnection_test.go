package main

// The life of the operator's connection to an external Broker: the
// condition while it connects, the keep alive that finds a broker that
// stopped answering, and the wait before each new try.

import (
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestAnExternalBrokerIsUnknownUntilTheBrokerAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		// The broker accepts the connection and never answers CONNECT.
		w.network.listen("broker.example:1883", func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()

		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.Unknown || c.Reason != reasonConnecting {
			t.Errorf("Reachable is %s %s while the broker has not answered, want Unknown %s", c.Status, c.Reason, reasonConnecting)
		}
		time.Sleep(handshakeTimeout)
		synctest.Wait()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.False || c.Reason != reasonUnreachable {
			t.Errorf("Reachable is %s %s after %s with no answer, want False %s", c.Status, c.Reason, handshakeTimeout, reasonUnreachable)
		}
	})
}

func TestABrokerThatStopsAnsweringIsUnreachableAfterOneAndAHalfKeepAlives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		connected := make(chan net.Conn, 1)
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected, silent: true}).serve)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()
		<-connected
		// The port refuses each later dial, so the condition shows the
		// connection that stopped answering.
		w.network.listen("broker.example:1883", func(conn net.Conn) { conn.Close() })

		time.Sleep(keepAlive*3/2 - 10*time.Second)
		synctest.Wait()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.True {
			t.Errorf("Reachable is %s %s before the keep alive ran out, want True", c.Status, c.Reason)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.False || c.Reason != reasonUnreachable {
			t.Errorf("Reachable is %s %s after the broker answered nothing for %s, want False %s",
				c.Status, c.Reason, keepAlive*3/2, reasonUnreachable)
		}
	})
}

// The wait after each failed dial doubles from firstWait to longestWait:
// in ten minutes, the operator dials at 0, 1, 3, 7, 15, 31, 63, 127,
// 255, and 511 seconds.
func TestTheOperatorDialsARefusingBrokerWithAGrowingWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		w.waitForIdle()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := w.network.dialCount("broker.example:1883"); got != 10 {
			t.Errorf("the operator dialed a refusing broker %d times in ten minutes, want 10", got)
		}
	})
}

// Mosquitto closes a client's connection when another client connects
// with its identifier. So two external Brokers that describe one broker
// connect with different identifiers, or each connection closes the
// other's without end.
func TestTwoExternalBrokersOfOneBrokerKeepTheirConnections(t *testing.T) {
	cases := []struct {
		name  string
		first broker
		other broker
	}{
		{"names that share their first nine characters", externalBrokerAt("faultdrill-ext", "mqtt://broker.example:1883"),
			externalBrokerAt("faultdrill-ext2", "mqtt://broker.example:1883")},
		{"one name in two namespaces", externalBrokerAt("house", "mqtt://broker.example:1883"),
			movedTo(externalBrokerAt("house", "mqtt://broker.example:1883"), "home")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				remote := &fakeMQTT{}
				w.network.listen("broker.example:1883", remote.serve)
				w.putBroker(c.first)
				w.putBroker(c.other)
				time.Sleep(10 * time.Minute)
				w.waitForIdle()

				if got := remote.takeoverCount(); got != 0 {
					t.Errorf("the broker closed %d connections for a second connection with the same client identifier, want 0", got)
				}
				for _, b := range []broker{c.first, c.other} {
					if got := conditionOf(t, w.broker(t, b.Namespace, b.Name), conditionReachable); got.Status != conditions.True {
						t.Errorf("Reachable of %s/%s is %s %s %q, want True", b.Namespace, b.Name, got.Status, got.Reason, got.Message)
					}
				}
			})
		})
	}
}

func movedTo(b broker, namespace string) broker {
	b.Namespace = namespace
	return b
}

// A session that opened shows that the broker is back, so the next try
// after the session closes waits the first wait, not the longest one.
func TestTheOperatorConnectsAgainSoonAfterASessionWithAnExternalBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.network.listen("broker.example:1883", func(conn net.Conn) { conn.Close() })
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		time.Sleep(4 * longestWait)
		connected := make(chan net.Conn, 2)
		w.network.listen("broker.example:1883", (&fakeMQTT{connected: connected}).serve)
		time.Sleep(longestWait)
		w.waitForIdle()
		time.Sleep(time.Minute)

		(<-connected).Close()
		time.Sleep(2 * firstWait)
		w.waitForIdle()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.True {
			t.Errorf("3 seconds after the broker closed a session of a minute, Reachable is %s %s %q, want True", c.Status, c.Reason, c.Message)
		}
	})
}

// A SYN to an address where nothing answers gets no answer, and the
// kernel retries it for about two minutes. The operator gives up on such
// a dial, and its next dial reaches the broker.
func TestADialToAnExternalBrokerThatNeverAnswersGivesWayToTheNextDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.network.listen("broker.example:1883", (&fakeMQTT{}).serve)
		w.network.answerNone("broker.example:1883")
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example:1883"))
		time.Sleep(6 * time.Second)
		w.waitForIdle()
		if c := conditionOf(t, w.broker(t, "media", "house"), conditionReachable); c.Status != conditions.True {
			t.Errorf("7 seconds after the Broker was created, with no answer to the first dial, Reachable is %s %s %q, want True",
				c.Status, c.Reason, c.Message)
		}
	})
}
