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

// The StatefulSet of the local Broker becoming available wakes the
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
		var statefulSet map[string]any
		w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet)
		statefulSet["status"] = map[string]any{"availableReplicas": 1}
		w.api.put(statefulSetsStore, statefulSet)
		w.waitForIdle()
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("2 seconds after the StatefulSet bus became available, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// setAvailable writes the number of available pods into the status of
// the StatefulSet bus, as the StatefulSet controller does.
func setAvailable(t *testing.T, w *world, replicas int) {
	t.Helper()
	var statefulSet map[string]any
	w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet)
	statefulSet["status"] = map[string]any{"availableReplicas": replicas}
	w.api.put(statefulSetsStore, statefulSet)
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
		time.Sleep(w.settings.certificates.BundlePropagation)
		w.waitForIdle()
		if trustedOf(t, w) == before {
			t.Fatalf("the broker's pod template trusts %q after the new CA signs, want the new bundle too", before)
		}

		// The StatefulSet controller replaces the pod, and the new pod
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

// When the local broker's pod is replaced, the operator's first dial
// can go out before kube-proxy removes the old pod's endpoint. The SYN
// then goes to an address where nothing answers, and the kernel retries
// it for about two minutes. The operator gives up on such a dial, and
// its next dial reaches the new pod.
func TestADialToALocalBrokerThatNeverAnswersGivesWayToTheNextDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		w.waitForIdle()

		w.network.answerNone("bus.media.svc:8883")
		local.drop()
		time.Sleep(9 * time.Second)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("10 seconds after the broker closed the session, with no answer to the first dial, Connected is %s %s %q, want True %s",
				c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// The StatefulSet of the local Broker can become available while a dial
// to the old pod's address waits for an answer. The wake waits in its
// channel until that dial gives up, and then the operator dials again
// at once.
func TestTheLocalBrokerBecomingAvailableDuringADialThatGetsNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		w.waitForIdle()
		w.network.answerNone("bus.media.svc:8883")
		local.drop()
		w.waitForIdle()

		setAvailable(t, w, 1)
		time.Sleep(4 * time.Second)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("6 seconds after the StatefulSet bus became available, during a dial that got no answer, Connected is %s %s %q, want True %s",
				c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}
