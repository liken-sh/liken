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
