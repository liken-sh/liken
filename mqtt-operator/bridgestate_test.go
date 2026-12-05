package main

// The Connected condition of a Bridge, from the state messages that
// Mosquitto publishes on the local end. The fake broker here is the
// local end: a TLS server with a certificate from the operator's own
// CA, which requires a client certificate, answers one SUBSCRIBE, and
// sends the retained state messages and each later one.

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"math/big"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// issuingPair answers the CA that signs now, with its key.
func issuingPair(t *testing.T, w *world) *caPair {
	t.Helper()
	var secret corev1.Secret
	if !w.api.stored(t, secretsStore, operatorNamespace, caSecretName, &secret) {
		t.Fatalf("the operator wrote no Secret %s", caSecretName)
	}
	state, err := decodeCAState(secret.Data, secret.Annotations)
	if err != nil {
		t.Fatalf("decoding the CA: %v", err)
	}
	return state.issuing
}

// fakeLocalBroker is the Mosquitto of a managed Broker, as the
// operator's state connection sees it.
type fakeLocalBroker struct {
	tls *tls.Config

	mu       sync.Mutex
	retained map[string]string
	clients  []string
	// ids are the client identifiers of the CONNECT packets.
	ids     []string
	filters []string
	conn    net.Conn
	// ended counts the connections that the operator closed.
	ended int
	// retainedFirst sends the retained messages before the SUBACK,
	// which MQTT 3.1.1 allows.
	retainedFirst bool
	// retainedLate is the wait between the SUBACK and the retained
	// messages, as on a network that delivers them in a later segment.
	// The broker reads the next packet after them, as Mosquitto does.
	retainedLate time.Duration
}

// startLocalBroker serves the Broker bus in media at its Service's
// address, with a server certificate from the operator's CA.
func startLocalBroker(t *testing.T, w *world) *fakeLocalBroker {
	t.Helper()
	ca := issuingPair(t, w)
	key, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(7),
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"bus.media.svc"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature},
		ca.cert, key.Public(), ca.key)
	if err != nil {
		t.Fatalf("signing the broker's certificate: %v", err)
	}
	clients := x509.NewCertPool()
	clients.AddCert(ca.cert)
	f := &fakeLocalBroker{retained: map[string]string{}, tls: &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		ClientCAs:    clients, ClientAuth: tls.RequireAndVerifyClientCert,
	}}
	w.network.listen("bus.media.svc:8883", f.serve)
	return f
}

// publishPacket is a PUBLISH of QoS 0 to a subscription that exists,
// which MQTT sends with the retain flag clear.
func publishPacket(topic, payload string) []byte {
	body := append(binary.BigEndian.AppendUint16(nil, uint16(len(topic))), topic...)
	body = append(body, payload...)
	return append(append([]byte{packetPublish << 4}, remainingLength(len(body))...), body...)
}

// retainedPacket is a retained message that a new subscription
// delivers, with the retain flag set.
func retainedPacket(topic, payload string) []byte {
	packet := publishPacket(topic, payload)
	packet[0] |= 0x01
	return packet
}

// publish retains a state message and sends it to the operator's
// connection.
func (f *fakeLocalBroker) publish(topic, payload string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retained[topic] = payload
	if f.conn != nil {
		_, _ = f.conn.Write(publishPacket(topic, payload))
	}
}

// drop closes the operator's connection, as a broker that restarts
// does.
func (f *fakeLocalBroker) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != nil {
		f.conn.Close()
		f.conn = nil
	}
}

func (f *fakeLocalBroker) serve(conn net.Conn) {
	unblocked := unblockedWrites(conn)
	secured := tls.Server(unblocked, f.tls)
	if err := secured.Handshake(); err != nil {
		unblocked.Close()
		return
	}
	reader := bufio.NewReader(secured)
	connect, err := readPacket(reader)
	if err != nil || connect.kind != packetConnect {
		secured.Close()
		return
	}
	// The CONNECT of MQTT 3.1.1 has 10 bytes before the client
	// identifier: the protocol's name, its level, the flags, and the
	// keep alive.
	id := string(connect.body[12 : 12+int(binary.BigEndian.Uint16(connect.body[10:]))])
	_, _ = secured.Write([]byte{packetConnack << 4, 2, 0, 0})
	subscription, err := readPacket(reader)
	if err != nil || subscription.kind != packetSubscribe {
		secured.Close()
		return
	}
	filter := string(subscription.body[4 : 4+int(binary.BigEndian.Uint16(subscription.body[2:]))])
	f.mu.Lock()
	f.clients = append(f.clients, secured.ConnectionState().PeerCertificates[0].Subject.CommonName)
	f.ids = append(f.ids, id)
	f.filters = append(f.filters, filter)
	if !f.retainedFirst {
		_, _ = secured.Write([]byte{packetSuback << 4, 3, 0, 1, 0})
	}
	time.Sleep(f.retainedLate)
	for topic, payload := range f.retained {
		_, _ = secured.Write(retainedPacket(topic, payload))
	}
	if f.retainedFirst {
		_, _ = secured.Write([]byte{packetSuback << 4, 3, 0, 1, 0})
	}
	f.conn = secured
	f.mu.Unlock()
	for {
		p, err := readPacket(reader)
		if err != nil {
			secured.Close()
			f.mu.Lock()
			f.ended++
			f.mu.Unlock()
			return
		}
		if p.kind == packetPingreq {
			f.mu.Lock()
			_, _ = secured.Write([]byte{packetPingresp << 4, 0})
			f.mu.Unlock()
		}
	}
}

// bridgeWorld runs the operator with the Broker bus, an external Broker
// house, and a Bridge from bus to house, with bus served by a fake
// broker.
func bridgeWorld(t *testing.T) (*world, *fakeLocalBroker) {
	t.Helper()
	w := startWorld(t)
	local := startLocalBroker(t, w)
	w.putBroker(managedBroker("bus"))
	w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
	// The watch of Bridges can deliver the Bridge before the watch of
	// Brokers delivers its ends, so the Brokers come first.
	w.waitForIdle()
	w.putBridge(bridgeTo("house", ""))
	w.waitForIdle()
	return w, local
}

func connectedOf(t *testing.T, w *world) condition {
	t.Helper()
	b := w.bridge(t, "media", "home-assistant")
	c, found := conditions.Find(b.Status.Conditions, conditionConnected)
	if !found {
		t.Fatalf("the Bridge has no %s condition; its conditions are %+v", conditionConnected, b.Status.Conditions)
	}
	return c
}

func TestABridgeIsConnectingUntilMosquittoReportsItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, _ := bridgeWorld(t)
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonConnecting {
			t.Errorf("Connected is %s %s %q, want Unknown %s", c.Status, c.Reason, c.Message, reasonConnecting)
		}
	})
}

// Mosquitto's state message moves the condition each way, and each
// transition posts one Event.
func TestABridgeIsConnectedWhileMosquittoReportsItsConnectionOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		topic := stateTopic(connectionName(t, w))
		local.publish(topic, "1")
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("after the message 1, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
		local.publish(topic, "0")
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.False || c.Reason != reasonDisconnected {
			t.Errorf("after the message 0, Connected is %s %s %q, want False %s", c.Status, c.Reason, c.Message, reasonDisconnected)
		}
		var reasons []string
		for _, event := range w.api.recorded.About(bridgeKind, "home-assistant") {
			reasons = append(reasons, event.Reason)
		}
		want := []string{reasonConnecting, reasonConnected, reasonDisconnected}
		if len(reasons) != len(want) || reasons[0] != want[0] || reasons[1] != want[1] || reasons[2] != want[2] {
			t.Errorf("the Bridge's Events have the reasons %v, want %v", reasons, want)
		}
	})
}

// A closed connection's message gives the command that shows
// Mosquitto's log, which names the reason. It names the broker's
// StatefulSet, because kubectl logs finds the pod through it.
func TestADisconnectedBridgeNamesTheCommandForMosquittosLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		topic := stateTopic(connectionName(t, w))
		local.publish(topic, "1")
		w.waitForIdle()
		local.publish(topic, "0")
		w.waitForIdle()
		want := "kubectl logs --namespace media statefulset/bus --container mosquitto"
		if c := connectedOf(t, w); !strings.HasSuffix(c.Message, want) {
			t.Errorf("Connected says %q, want it to end with %q", c.Message, want)
		}
	})
}

// The state that Mosquitto retained from the bridge's last connection
// name is about settings that Mosquitto no longer runs.
func TestTheStateOfAnEarlierConfigurationDoesNotMoveTheCondition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.publish(stateTopic(connectionName(t, w)), "1")
		w.waitForIdle()
		b := w.bridge(t, "media", "home-assistant")
		b.Spec.Topics = append(b.Spec.Topics, bridgeTopic{Pattern: "plays/+/+/status", Direction: directionOut})
		w.putBridge(b)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonConnecting {
			t.Errorf("after a new topic, Connected is %s %s %q, want Unknown %s", c.Status, c.Reason, c.Message, reasonConnecting)
		}
	})
}

func TestABridgesStateIsUnavailableWhileTheOperatorCannotReachTheLocalBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(managedBroker("bus"))
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonStateUnavailable {
			t.Errorf("with no broker at bus.media.svc:8883, Connected is %s %s %q, want Unknown %s",
				c.Status, c.Reason, c.Message, reasonStateUnavailable)
		}
	})
}

// A broker that drops the connection makes the state unknown, and the
// operator connects again and reads the retained state.
func TestTheOperatorReadsTheStateAgainAfterTheLocalBrokerDropsTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		topic := stateTopic(connectionName(t, w))
		local.publish(topic, "1")
		w.waitForIdle()
		w.network.listen("bus.media.svc:8883", func(conn net.Conn) { conn.Close() })
		local.drop()
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonStateUnavailable {
			t.Errorf("after the connection dropped, Connected is %s %s %q, want Unknown %s", c.Status, c.Reason, c.Message, reasonStateUnavailable)
		}
		w.network.listen("bus.media.svc:8883", local.serve)
		time.Sleep(longestWait)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("after the broker came back, Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// The operator signs its own certificate, for its own ServiceAccount,
// and subscribes to the state of every bridge.
func TestTheOperatorReadsTheStateWithACertificateOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, local := bridgeWorld(t)
		local.mu.Lock()
		defer local.mu.Unlock()
		if len(local.clients) != 1 || local.clients[0] != "system:serviceaccount:liken-system:mqtt-operator" {
			t.Errorf("the broker saw the clients %q, want system:serviceaccount:liken-system:mqtt-operator once", local.clients)
		}
		// Mosquitto lets any client publish to $SYS/broker/connection/+/state,
		// and to no other topic under $SYS.
		if len(local.filters) != 1 || local.filters[0] != "$SYS/broker/bridges/+/state" {
			t.Errorf("the operator subscribed to %q, want $SYS/broker/bridges/+/state", local.filters)
		}
	})
}

// A Broker that runs no bridge gets no connection from the operator,
// and the connection closes when the last Bridge goes.
func TestTheOperatorConnectsOnlyToABrokerThatRunsABridge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		local := startLocalBroker(t, w)
		w.putBroker(managedBroker("bus"))
		w.waitForIdle()
		if got := w.network.dialCount("bus.media.svc:8883"); got != 0 {
			t.Errorf("the operator dialed a Broker with no Bridge %d times, want 0", got)
		}
		w.putBroker(externalBrokerAt("house", "mqtt://broker.example"))
		w.putBridge(bridgeTo("house", ""))
		w.waitForIdle()
		w.api.remove(bridgesStore, "media", "home-assistant")
		w.waitForIdle()
		local.mu.Lock()
		defer local.mu.Unlock()
		if local.ended != 1 {
			t.Errorf("the operator closed %d connections to bus after its last Bridge was deleted, want 1", local.ended)
		}
	})
}

func TestTheOperatorReadsAStateThatArrivesBeforeTheSubscriptionIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		local.mu.Lock()
		local.retainedFirst = true
		local.retained[stateTopic(connectionName(t, w))] = "1"
		local.mu.Unlock()
		local.drop()
		time.Sleep(longestWait)
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.True || c.Reason != reasonConnected {
			t.Errorf("Connected is %s %s %q, want True %s", c.Status, c.Reason, c.Message, reasonConnected)
		}
	})
}

// Mosquitto disconnects a client when another client connects with its
// identifier, and no setting of Mosquitto 2.1.4 ties an identifier to a
// certificate. So the operator's identifier is new in each process, and
// no other client of the broker can know it.
func TestTheOperatorConnectsWithAnIdentifierThatNoOtherClientKnows(t *testing.T) {
	var ids []string
	for range 2 {
		synctest.Test(t, func(t *testing.T) {
			_, local := bridgeWorld(t)
			local.mu.Lock()
			defer local.mu.Unlock()
			ids = append(ids, local.ids...)
		})
	}
	if len(ids) != 2 || ids[0] == ids[1] || !regexp.MustCompile(`^mqtt-operator-[A-Z2-7]{26}$`).MatchString(ids[0]) {
		t.Errorf("two copies of the operator connected as %q, want two different identifiers of mqtt-operator- and 26 random characters", ids)
	}
}
