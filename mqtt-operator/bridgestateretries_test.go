package main

// The waits of the operator's connection to a local Broker. The
// connection backs off while the broker refuses it, and it connects
// again soon once the broker is back.

import (
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// refuseLocalBroker makes the address of the Broker bus refuse each
// connection after its TLS handshake starts, as a pod that is not ready
// does, for long enough that the wait before the next try grows to its
// longest.
func refuseLocalBroker(w *world) {
	w.network.listen("bus.media.svc:8883", func(conn net.Conn) { conn.Close() })
	time.Sleep(4 * longestWait)
}

// A session that opened shows that the broker is back, so the next try
// after the session closes waits the first wait, not the longest one.
func TestTheOperatorConnectsAgainSoonAfterASessionThatOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		w.waitForIdle()
		local.drop()
		refuseLocalBroker(w)
		w.network.listen("bus.media.svc:8883", local.serve)
		time.Sleep(longestWait)
		w.waitForIdle()
		time.Sleep(time.Minute)

		local.drop()
		time.Sleep(2 * firstWait)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("3 seconds after the broker closed a session of a minute, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// The Deployment of the local Broker becoming available wakes the
// connection, so the operator does not wait out the longest wait to
// read the state of a broker that is back.
func TestTheLocalBrokerBecomingAvailableWakesTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		w.waitForIdle()
		local.drop()
		refuseLocalBroker(w)

		w.network.listen("bus.media.svc:8883", local.serve)
		var deployment map[string]any
		w.api.stored(t, deploymentsStore, "media", "bus", &deployment)
		deployment["status"] = map[string]any{"availableReplicas": 1}
		w.api.put(deploymentsStore, deployment)
		w.waitForIdle()
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("2 seconds after the Deployment bus became available, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// setAvailable writes the number of available pods into the status of
// the Deployment bus, as the Deployment controller does.
func setAvailable(t *testing.T, w *world, replicas int) {
	t.Helper()
	var deployment map[string]any
	w.api.stored(t, deploymentsStore, "media", "bus", &deployment)
	deployment["status"] = map[string]any{"availableReplicas": replicas}
	w.api.put(deploymentsStore, deployment)
	w.waitForIdle()
}

// After the CA's Secret is deleted, the operator has no certificate to
// connect with until the new CA signs, so a connection that closed in
// that time backs off. The new CA's first signature changes the
// broker's pod template, which replaces the pod. The replaced pod
// becoming available wakes the connection, so the CA's return needs no
// wake of its own.
func TestTheBrokersPodReplacedWhenTheNewCASignsWakesTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		setAvailable(t, w, 1)
		before := trustedOf(t, w)
		w.api.remove(secretsStore, operatorNamespace, caSecretName)
		w.waitForIdle()
		local.drop()
		time.Sleep(w.settings.bundlePropagation)
		w.waitForIdle()
		if trustedOf(t, w) == before {
			t.Fatalf("the broker's pod template trusts %q after the new CA signs, want the new bundle too", before)
		}

		// The Deployment controller replaces the pod, and the new pod
		// trusts the new CA.
		setAvailable(t, w, 0)
		replaced := startLocalBroker(t, w)
		replaced.publish(stateTopic(connectionName(t, w)), "1")
		setAvailable(t, w, 1)
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("a second after the replaced pod became available, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}
