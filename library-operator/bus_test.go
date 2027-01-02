package main

// These tests run the client against a fake broker on the far end of a
// net.Pipe, so the connect handshake, the subscription resend, the
// publish path, and the inbound delivery are proved with no TCP and no
// Mosquitto. Each test runs in a synctest bubble, so a reconnect waits
// out the client's own backoff on the bubble's clock.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// busTestTimeout bounds every wait. It exceeds the longest backoff the
// client waits, so a client that works always reconnects within it.
const busTestTimeout = 2 * busMaxBackoff

// A brokerPublish is one message the broker read from the client.
type brokerPublish struct {
	topic    string
	payload  []byte
	retained bool
}

// fakeBroker is the far end of a pipe: it completes the CONNECT
// handshake, answers each SUBSCRIBE with a SUBACK, records every
// PUBLISH, and can push a PUBLISH back at the client the way Mosquitto
// pushes a retained message to a new subscriber.
type fakeBroker struct {
	conn   net.Conn
	reader *bufio.Reader
	subs   chan string
	pubs   chan brokerPublish
}

func newFakeBroker(conn net.Conn) *fakeBroker {
	broker := &fakeBroker{
		conn:   conn,
		reader: bufio.NewReader(conn),
		// Most tests read no filter, and a client that subscribes while it
		// connects sends each of its filters twice.
		subs: make(chan string, 32),
		pubs: make(chan brokerPublish, 8),
	}
	go broker.serve()
	return broker
}

func (b *fakeBroker) serve() {
	first, _, err := readPacket(b.reader)
	if err != nil || first&0xF0 != mqttConnect {
		return
	}
	// CONNACK: acknowledge flags 0x00 and return code 0x00.
	if _, err := b.conn.Write([]byte{mqttConnack, 0x02, 0x00, 0x00}); err != nil {
		return
	}
	for {
		first, body, err := readPacket(b.reader)
		if err != nil {
			return
		}
		switch first & 0xF0 {
		case mqttSubscribe:
			packetID := body[0:2]
			_, filter, _ := readTopicFilter(body[2:])
			// SUBACK: the echoed packet identifier and one granted QoS.
			b.conn.Write([]byte{mqttSuback, 0x03, packetID[0], packetID[1], 0x00})
			b.subs <- filter
		case mqttPublish:
			topic, payload, ok := parsePublish(body)
			if ok {
				b.pubs <- brokerPublish{topic: topic, payload: payload, retained: first&0x01 != 0}
			}
		case mqttPingreq:
			b.conn.Write([]byte{mqttPingresp, 0x00})
		}
	}
}

// push sends the client a retained message, the way the broker
// delivers a topic's last value to a fresh subscriber.
func (b *fakeBroker) push(topic string, payload []byte) {
	b.conn.Write(frameOf(encodePublish(topic, payload, true)))
}

// readTopicFilter reads the length-prefixed filter a SUBSCRIBE carries.
func readTopicFilter(body []byte) (int, string, bool) {
	if len(body) < 2 {
		return 0, "", false
	}
	length := int(body[0])<<8 | int(body[1])
	if len(body) < 2+length {
		return 0, "", false
	}
	return 2 + length, string(body[2 : 2+length]), true
}

// startBus wires a client to a dialer that hands out the pipe ends in
// order and blocks once they run out, so a client that reconnects past
// the scripted connections waits instead of spinning. Run stops when
// the test's context ends.
func startBus(t *testing.T, count int, will *busWill, handler busHandler) (*Bus, []*fakeBroker, <-chan *Bus) {
	t.Helper()
	conns := make(chan net.Conn, count)
	brokers := make([]*fakeBroker, count)
	for index := range brokers {
		near, far := net.Pipe()
		conns <- near
		brokers[index] = newFakeBroker(far)
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
	}

	connected := make(chan *Bus, count)
	bus := newBus("pipe", "library-operator", will, func(b *Bus) { connected <- b }, handler)
	bus.dial = func(ctx context.Context) (net.Conn, error) {
		select {
		case conn := <-conns:
			return conn, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go bus.Run(ctx)
	return bus, brokers, connected
}

func waitForConnect(t *testing.T, connected <-chan *Bus) {
	t.Helper()
	select {
	case <-connected:
	case <-time.After(busTestTimeout):
		t.Fatal("the client never connected")
	}
}

func waitForString(t *testing.T, values <-chan string) string {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(busTestTimeout):
		t.Fatal("nothing arrived on the channel")
		return ""
	}
}

func waitForPublish(t *testing.T, values <-chan brokerPublish) brokerPublish {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(busTestTimeout):
		t.Fatal("no publish reached the broker")
		return brokerPublish{}
	}
}

// The client connects, calls onConnect, and re-sends every remembered
// subscription on that connection.
func TestBusConnectsAndSendsRememberedSubscriptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		bus.Subscribe("liken/library/libraries/+/+/status")

		waitForConnect(t, connected)
		if got := waitForString(t, brokers[0].subs); got != "liken/library/libraries/+/+/status" {
			t.Errorf("subscription = %q", got)
		}
	})
}

// A publish from the caller reaches the broker with its topic, its
// payload, and its retain flag.
func TestBusPublishesToTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)

		bus.Publish("liken/library/libraries/house/movies/status", []byte(`{"titles":12}`), true)

		got := waitForPublish(t, brokers[0].pubs)
		if got.topic != "liken/library/libraries/house/movies/status" {
			t.Errorf("topic = %q", got.topic)
		}
		if string(got.payload) != `{"titles":12}` {
			t.Errorf("payload = %q", got.payload)
		}
		if !got.retained {
			t.Error("the publish was not retained")
		}
	})
}

// A message the broker pushes reaches the handler with its topic and
// payload.
func TestBusDeliversAnInboundPublishToTheHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		received := make(chan brokerPublish, 1)
		handler := func(topic string, payload []byte) {
			received <- brokerPublish{topic: topic, payload: append([]byte(nil), payload...)}
		}
		_, brokers, connected := startBus(t, 1, nil, handler)
		waitForConnect(t, connected)

		brokers[0].push("liken/library/libraries/house/movies/status", []byte(`{"titles":0}`))

		select {
		case got := <-received:
			if got.topic != "liken/library/libraries/house/movies/status" {
				t.Errorf("topic = %q", got.topic)
			}
			if string(got.payload) != `{"titles":0}` {
				t.Errorf("payload = %q", got.payload)
			}
		case <-time.After(busTestTimeout):
			t.Fatal("the handler read nothing the broker pushed")
		}
	})
}

// A dropped connection reconnects, and the remembered subscription
// goes out again on the new connection with no second Subscribe call.
func TestBusResendsSubscriptionsAfterAReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 2, nil, nil)
		bus.Subscribe("liken/library/libraries/+/+/status")

		waitForConnect(t, connected)
		if got := waitForString(t, brokers[0].subs); got != "liken/library/libraries/+/+/status" {
			t.Fatalf("first subscription = %q", got)
		}

		// Drop the first connection. The client reconnects onto the second
		// broker and re-sends the filter it remembers.
		brokers[0].conn.Close()

		waitForConnect(t, connected)
		if got := waitForString(t, brokers[1].subs); got != "liken/library/libraries/+/+/status" {
			t.Errorf("resent subscription = %q", got)
		}
	})
}

// A publish made while the client is disconnected is dropped at QoS 0,
// and the caller re-publishes from onConnect once the connection
// returns.
func TestBusDropsAPublishWhileDisconnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := newBus("pipe", "library-operator", nil, nil, nil)
		// No connection is ever dialed, so out stays nil and the publish
		// has nowhere to go.
		bus.Publish("liken/library/libraries/house/movies/status", []byte("x"), true)
		// The test proves only that the call returns and panics on nothing.
	})
}

// misbehavingBroker answers one CONNECT with the bytes the test hands
// it and then closes. It is every way a handshake fails short of a
// dead socket.
func misbehavingBroker(conn net.Conn, answer []byte) {
	go func() {
		defer conn.Close()
		if _, _, err := readPacket(bufio.NewReader(conn)); err != nil {
			return
		}
		conn.Write(answer)
	}()
}

// A handshake that does not reach a CONNACK ends the session, and the
// client dials again. The second connection completing is what proves
// the first ended.
func TestBusDialsAgainWhenTheHandshakeFails(t *testing.T) {
	cases := []struct {
		name   string
		answer []byte
	}{
		{name: "the broker refuses the connection", answer: []byte{mqttConnack, 0x02, 0x00, 0x05}},
		{name: "the broker answers with a packet that is not a CONNACK", answer: []byte{mqttPingresp, 0x00}},
		{name: "the broker closes the connection", answer: nil},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				refusedNear, refusedFar := net.Pipe()
				acceptedNear, acceptedFar := net.Pipe()
				t.Cleanup(func() {
					refusedNear.Close()
					refusedFar.Close()
					acceptedNear.Close()
					acceptedFar.Close()
				})
				misbehavingBroker(refusedFar, each.answer)
				broker := newFakeBroker(acceptedFar)

				conns := make(chan net.Conn, 2)
				conns <- refusedNear
				conns <- acceptedNear
				connected := make(chan *Bus, 2)
				bus := newBus("pipe", "library-operator", nil, func(b *Bus) { connected <- b }, nil)
				bus.dial = func(ctx context.Context) (net.Conn, error) {
					select {
					case conn := <-conns:
						return conn, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				go bus.Run(ctx)

				waitForConnect(t, connected)
				bus.Publish("liken/library/libraries/house/movies/availability", []byte(availabilityOnline), true)
				if got := waitForPublish(t, broker.pubs); string(got.payload) != availabilityOnline {
					t.Errorf("payload = %q, want %q", got.payload, availabilityOnline)
				}
			})
		})
	}
}

// A broker that is down is a failed dial, and the client waits a
// growing backoff between attempts instead of spinning on the address:
// the floor after the first failure, and twice the floor after the
// second. A random part shortens each wait by up to half.
func TestBusDialsAgainAfterAFailedDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		newFakeBroker(far)

		var attempts atomic.Int32
		connected := make(chan *Bus, 1)
		bus := newBus("pipe", "library-operator", nil, func(b *Bus) { connected <- b }, nil)
		bus.dial = func(context.Context) (net.Conn, error) {
			if attempts.Add(1) <= 2 {
				return nil, errors.New("no broker answers at this address")
			}
			return near, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		started := time.Now()
		go bus.Run(ctx)

		waitForConnect(t, connected)
		if got := attempts.Load(); got != 3 {
			t.Errorf("dials = %d, want 3", got)
		}
		if waited, most := time.Since(started), busMinBackoff+2*busMinBackoff; waited < most/2 || waited >= most {
			t.Errorf("connected after %s, want at least %s and less than %s", waited, most/2, most)
		}
	})
}

// Two clients that lose the broker at the same moment dial again at
// different moments, so a broker that restarts does not get every
// client's dial at once.
func TestBusClientsThatFailTogetherDialAgainApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		retried := make(chan time.Duration, 2)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		started := time.Now()
		for _, name := range []string{"progress/house/progress", "progress/den/progress"} {
			var attempts atomic.Int32
			bus := newBus("pipe", name, nil, nil, nil)
			bus.log = io.Discard
			bus.dial = func(ctx context.Context) (net.Conn, error) {
				if attempts.Add(1) == 2 {
					retried <- time.Since(started)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return nil, errors.New("no broker answers at this address")
			}
			go bus.Run(ctx)
		}

		first, second := <-retried, <-retried

		if first == second {
			t.Errorf("both clients dialed again after %s, want different moments", first)
		}
	})
}

// A subscription made while the client is connected goes out on that
// connection, so a caller that subscribes late does not wait for a
// reconnect to hear anything.
func TestBusSendsASubscriptionMadeWhileConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)

		bus.Subscribe("liken/library/libraries/+/+/availability")

		if got := waitForString(t, brokers[0].subs); got != "liken/library/libraries/+/+/availability" {
			t.Errorf("subscription = %q", got)
		}
	})
}

// The protocol reserves packet identifier zero, so the counter skips it
// when it wraps.
func TestPacketIdentifiersSkipZeroWhenTheyWrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := newBus("pipe", "library-operator", nil, nil, nil)
		bus.packetID = 65535

		if got := bus.nextPacketID(); got != 1 {
			t.Errorf("identifier = %d, want 1", got)
		}
	})
}

// A client dials an mqtt:// address over TCP. Every other test hands the client
// a pipe, so this one proves the dialer that production runs.
func TestBusDialsItsAddressOverTCP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	accepted := make(chan *fakeBroker, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { conn.Close() })
		accepted <- newFakeBroker(conn)
	}()
	connected := make(chan *Bus, 1)
	bus := newBus("mqtt://"+listener.Addr().String(), "library-operator", nil, func(b *Bus) { connected <- b }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	go bus.Run(ctx)

	waitForConnect(t, connected)
	bus.Publish("liken/library/libraries/house/movies/availability", []byte(availabilityOnline), true)
	if got := waitForPublish(t, (<-accepted).pubs); string(got.payload) != availabilityOnline {
		t.Errorf("payload = %q, want %q", got.payload, availabilityOnline)
	}
}

// One broker serves every namespace, and a Kubernetes name can contain a
// hyphen. An identifier that joined the namespace and the name with a
// hyphen gave the Catalog left in den-tv and the Catalog tv-left in den
// one identifier, and the broker closes the older session when a second
// client connects with it. No Kubernetes name contains a slash.
func TestAClientIdentifierKeepsTheNamespaceAndTheNameApart(t *testing.T) {
	cases := []struct{ namespace, name, want string }{
		{"den-tv", "left", "report/den-tv/left"},
		{"den", "tv-left", "report/den/tv-left"},
	}
	for _, c := range cases {
		if got := busClientID(reportMode, c.namespace, c.name); got != c.want {
			t.Errorf("busClientID(%q, %q) = %q, want %q", c.namespace, c.name, got, c.want)
		}
	}
}

// The operator's client connects with its role, its own namespace, and the
// name of its Deployment.
func TestTheOperatorConnectsWithItsRoleNamespaceAndName(t *testing.T) {
	bus := newOperator(nil, images{}, testBrokerName, defaultTopicBase, "liken-system", "").bus

	if want := "operator/liken-system/library-operator"; bus.clientID != want {
		t.Errorf("the client identifier is %q, want %q", bus.clientID, want)
	}
}

// scanTestTimeout bounds every wait: long enough that a loaded machine
// still passes, short enough that a broken scanner fails in seconds.
const scanTestTimeout = 5 * time.Second

// testBroker answers a dialer for a bus and the brokers it reaches. Each
// dial opens a pipe and serves its far end with a new fake broker, the
// one the bus tests use, so a client that reconnects reaches a fresh
// broker, and a test in a synctest bubble opens no socket.
func testBroker(t *testing.T) (dial func(context.Context) (net.Conn, error), accepted <-chan *fakeBroker) {
	t.Helper()
	brokers := make(chan *fakeBroker, 32)
	return func(ctx context.Context) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		select {
		case brokers <- newFakeBroker(far):
			return near, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, brokers
}

func waitForBroker(t *testing.T, accepted <-chan *fakeBroker) *fakeBroker {
	t.Helper()
	select {
	case broker := <-accepted:
		return broker
	case <-time.After(scanTestTimeout):
		t.Fatal("the scanner never reached the broker")
		return nil
	}
}

// Reads the broker's publishes until one arrives on the topic the
// test wants, and fails when none does.
func waitForTopic(t *testing.T, broker *fakeBroker, topic string) brokerPublish {
	t.Helper()
	deadline := time.After(scanTestTimeout)
	for {
		select {
		case got := <-broker.pubs:
			if got.topic == topic {
				return got
			}
		case <-deadline:
			t.Fatalf("no publish reached the broker on %q", topic)
			return brokerPublish{}
		}
	}
}
