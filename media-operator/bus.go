package main

// Bus is an MQTT 3.1.1 client for one broker. It keeps one connection
// open, over TCP or TLS (busaddress.go), and reconnects with backoff
// when the connection fails. Retarget names another broker, and the
// client closes its connection and dials the new one at once.
//
// Only the writer goroutine writes the connection, because two
// goroutines writing one connection would interleave their bytes and
// corrupt a packet. Publish and Subscribe encode a complete frame and
// put it on a channel, and the writer sends it.

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"sort"
	"sync"
	"time"
)

// busKeepalive is the keepalive interval in seconds that the client
// sends in CONNECT. The writer sends a PINGREQ when nothing has been
// written for half of it, so the broker hears from the client within
// the interval. When the write queue already holds busQueueDepth
// frames, a new frame is dropped, which QoS 0 permits.
const (
	busKeepalive  = 30
	busQueueDepth = 64
)

const (
	busMinBackoff = time.Second
	busMaxBackoff = 30 * time.Second
)

// busHandler receives the topic and payload of one inbound message. The
// Bus calls it on the reader goroutine, so a handler that blocks delays
// every later message on the connection.
type busHandler func(topic string, payload []byte)

// busWill is the MQTT Last Will that the client sends in CONNECT. The
// broker publishes it when the connection ends without a DISCONNECT, so
// a killed pod's availability topic reads offline.
type busWill struct {
	Topic    string
	Payload  []byte
	Retained bool
}

// Bus keeps filters and packetID across reconnects. out is the write
// queue of the open session, and nil while the client is disconnected.
// mutex guards filters, out, and packetID.
type Bus struct {
	clientID  string
	will      *busWill
	onConnect func(*Bus)
	handler   busHandler

	// dial opens a connection to the target, with TLS for mqtts://.
	// network opens the TCP connection under it. A test replaces either
	// one.
	dial    func(context.Context, *busTarget) (net.Conn, error)
	network func(ctx context.Context, address string) (net.Conn, error)

	// retainedHandler, when set, receives the messages that have the
	// retain flag, and handler receives the rest. The broker sets the
	// flag only on a stored message that it sends because of a new
	// subscription (MQTT 3.1.1, 3.3.1.3), so the flag separates the state
	// before the subscription from the changes after it. Set it before
	// Run.
	retainedHandler busHandler

	// mutex guards filters, out, packetID, target, and retargeted.
	// target is nil while the client has no broker, and Run then dials
	// nothing. retargeted is closed when Retarget replaces the target,
	// and Retarget puts a new channel in its place.
	mutex      sync.Mutex
	filters    map[string]struct{}
	out        chan []byte
	packetID   uint16
	target     *busTarget
	retargeted chan struct{}
}

// newBus returns a client of target. A nil target dials nothing until
// Retarget names a broker. Run starts it. onConnect, when set, runs
// after each CONNACK and after the stored subscriptions are sent.
func newBus(target *busTarget, clientID string, will *busWill, onConnect func(*Bus), handler busHandler) *Bus {
	bus := &Bus{
		clientID:   clientID,
		will:       will,
		onConnect:  onConnect,
		handler:    handler,
		filters:    map[string]struct{}{},
		target:     target,
		retargeted: make(chan struct{}),
	}
	bus.network = func(ctx context.Context, address string) (net.Conn, error) {
		dialer := &net.Dialer{}
		return dialer.DialContext(ctx, "tcp", address)
	}
	bus.dial = bus.dialTarget
	return bus
}

// busHandshakeTimeout bounds the TLS handshake, so a peer that accepts
// the connection and sends nothing does not hold the dial.
const busHandshakeTimeout = 30 * time.Second

// dialTarget opens a TCP connection to the target, and a TLS session
// over it for mqtts://.
func (b *Bus) dialTarget(ctx context.Context, target *busTarget) (net.Conn, error) {
	var config *tls.Config
	if target.tls != nil {
		var err error
		if config, err = target.tls.config(); err != nil {
			return nil, err
		}
	}
	conn, err := b.network(ctx, target.dial)
	if err != nil || config == nil {
		return conn, err
	}
	secured := tls.Client(conn, config)
	handshake, cancel := context.WithTimeout(ctx, busHandshakeTimeout)
	defer cancel()
	if err := secured.HandshakeContext(handshake); err != nil {
		conn.Close()
		return nil, fmt.Errorf("the TLS handshake with %s: %w", target.address, err)
	}
	return secured, nil
}

// Retarget makes the client use target from now on. It closes the open
// connection, and Run dials the new target at once. A nil target closes
// the connection and dials nothing.
func (b *Bus) Retarget(target *busTarget) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.target = target
	close(b.retargeted)
	b.retargeted = make(chan struct{})
}

// currentTarget returns the target and the channel that Retarget closes
// when it replaces it.
func (b *Bus) currentTarget() (*busTarget, <-chan struct{}) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.target, b.retargeted
}

// Run keeps a session open until ctx ends. When a session ends, it
// waits and dials again. After a session that got a CONNACK it waits
// busMinBackoff, so a connection that drops after an hour reconnects
// quickly. After each attempt that got no CONNACK the wait doubles, up
// to busMaxBackoff, so a broker that is down does not get a tight
// reconnect loop.
//
// While the client has no target, Run waits for Retarget. A session that
// ended because of Retarget dials the new target with no wait, and
// starts the backoff again.
func (b *Bus) Run(ctx context.Context) {
	backoff := busMinBackoff
	for ctx.Err() == nil {
		target, retargeted := b.currentTarget()
		if target == nil {
			select {
			case <-ctx.Done():
				return
			case <-retargeted:
				continue
			}
		}
		connected := b.runSession(ctx, target, retargeted)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = busMinBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-retargeted:
			backoff = busMinBackoff
			continue
		case <-time.After(backoff):
		}
		if !connected {
			backoff *= 2
			if backoff > busMaxBackoff {
				backoff = busMaxBackoff
			}
		}
	}
}

// runSession dials, sends CONNECT, and serves the connection until the
// reader or the writer fails, ctx ends, or retargeted closes. It returns
// true when the broker sent a CONNACK.
func (b *Bus) runSession(parent context.Context, target *busTarget, retargeted <-chan struct{}) (connected bool) {
	parent, stopRetarget := context.WithCancel(parent)
	defer stopRetarget()
	go func() {
		select {
		case <-retargeted:
			stopRetarget()
		case <-parent.Done():
		}
	}()
	conn, err := b.dial(parent, target)
	if err != nil {
		if parent.Err() == nil {
			fmt.Fprintf(os.Stderr, "bus: dialing %s: %v\n", target.address, err)
		}
		return false
	}
	defer conn.Close()
	// Closing the connection ends a CONNECT that waits for its CONNACK,
	// so Retarget does not wait for a broker that sends nothing.
	defer context.AfterFunc(parent, func() { conn.Close() })()

	connect, err := encodeConnect(b.clientID, busKeepalive, b.will)
	if err != nil {
		fmt.Fprintf(os.Stderr, "encoding the CONNECT packet: %v\n", err)
		return false
	}
	if _, err := conn.Write(connect); err != nil {
		return false
	}
	reader := bufio.NewReader(conn)
	first, body, err := readPacket(reader)
	if err != nil || first&0xF0 != mqttConnack {
		return false
	}
	if err := parseConnack(body); err != nil {
		fmt.Fprintf(os.Stderr, "bus: %s refused the connection: %v\n", target.address, err)
		return false
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// Closing the connection makes the blocked Read in readLoop return,
	// so a silent broker cannot keep the session open after ctx ends.
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	out := make(chan []byte, busQueueDepth)
	b.mutex.Lock()
	b.out = out
	b.mutex.Unlock()
	defer func() {
		b.mutex.Lock()
		b.out = nil
		b.mutex.Unlock()
	}()

	var writing sync.WaitGroup
	writing.Add(1)
	go func() {
		defer writing.Done()
		// When the writer fails, cancel closes the connection, which
		// ends readLoop.
		defer cancel()
		b.writeLoop(ctx, conn, out)
	}()

	// The SUBSCRIBE frames go on the queue before anything that
	// onConnect publishes, so the broker receives them first.
	b.resubscribe(out)
	if b.onConnect != nil {
		b.onConnect(b)
	}

	b.readLoop(reader)
	cancel()
	writing.Wait()
	return true
}

// writeLoop is the only writer of conn. It sends each queued frame and
// the PINGREQ of the keepalive.
func (b *Bus) writeLoop(ctx context.Context, conn net.Conn, out <-chan []byte) {
	idle := time.Duration(busKeepalive) * time.Second / 2
	ticker := time.NewTicker(idle)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-out:
			if _, err := conn.Write(frame); err != nil {
				return
			}
			last = time.Now()
		case <-ticker.C:
			if time.Since(last) >= idle {
				if _, err := conn.Write(encodePingreq()); err != nil {
					return
				}
				last = time.Now()
			}
		}
	}
}

// readLoop passes each inbound PUBLISH to retainedHandler or handler
// until a read fails. It ignores every other packet, because a client
// that subscribes at QoS 0 has nothing to do with a SUBACK or a
// PINGRESP.
func (b *Bus) readLoop(reader *bufio.Reader) {
	for {
		first, body, err := readPacket(reader)
		if err != nil {
			return
		}
		if first&0xF0 == mqttPublish {
			topic, payload, ok := parsePublish(body)
			switch {
			case !ok:
			case first&mqttRetainFlag != 0 && b.retainedHandler != nil:
				b.retainedHandler(topic, payload)
			case b.handler != nil:
				b.handler(topic, payload)
			}
		}
	}
}

// Publish queues a QoS 0 PUBLISH and is safe to call from any
// goroutine. It returns true when the frame reached the queue, and
// false when the client is disconnected or the queue is full. A caller
// that skips payloads it already published records a payload only
// after true, so a dropped frame is sent on the next try, and it
// publishes its retained state again from onConnect.
//
// A message too long for one packet is refused with a line on stderr,
// because the broker would close the connection on the malformed packet
// and every frame queued behind it would be lost.
func (b *Bus) Publish(topic string, payload []byte, retained bool) bool {
	b.mutex.Lock()
	out := b.out
	b.mutex.Unlock()
	if out == nil {
		return false
	}
	frame, err := encodePublish(topic, payload, retained)
	if err != nil {
		fmt.Fprintf(os.Stderr, "publishing to %s: %v\n", topic, err)
		return false
	}
	select {
	case out <- frame:
		return true
	default:
		return false
	}
}

// Connected reports whether a session is open. A caller whose publish
// is the only record of an action, such as clearing a retained topic,
// checks it first and retries on a later pass while it is false.
func (b *Bus) Connected() bool {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.out != nil
}

// Subscribe stores the filter and queues a SUBSCRIBE when a session is
// open. Each new session sends every stored filter, so a SUBSCRIBE
// dropped on a full queue or a closed connection is sent at the next
// reconnect. A filter too long for one packet is refused with a line on
// stderr and is not stored.
func (b *Bus) Subscribe(filter string) {
	b.mutex.Lock()
	frame, err := encodeSubscribe(b.nextPacketID(), filter)
	if err != nil {
		b.mutex.Unlock()
		fmt.Fprintf(os.Stderr, "subscribing to %s: %v\n", filter, err)
		return
	}
	b.filters[filter] = struct{}{}
	out := b.out
	b.mutex.Unlock()
	if out == nil {
		return
	}
	select {
	case out <- frame:
	default:
	}
}

// resubscribe queues a SUBSCRIBE for every stored filter, in sorted
// order, so every reconnect sends the same frames.
func (b *Bus) resubscribe(out chan<- []byte) {
	b.mutex.Lock()
	filters := make([]string, 0, len(b.filters))
	for filter := range b.filters {
		filters = append(filters, filter)
	}
	frames := make([][]byte, 0, len(filters))
	sort.Strings(filters)
	for _, filter := range filters {
		// Subscribe stores only filters that encode.
		frame, err := encodeSubscribe(b.nextPacketID(), filter)
		if err != nil {
			continue
		}
		frames = append(frames, frame)
	}
	b.mutex.Unlock()
	for _, frame := range frames {
		select {
		case out <- frame:
		default:
		}
	}
}

// nextPacketID returns the packet identifier for a SUBSCRIBE. MQTT
// reserves zero, so the counter wraps to 1. The caller holds the mutex.
func (b *Bus) nextPacketID() uint16 {
	b.packetID++
	if b.packetID == 0 {
		b.packetID = 1
	}
	return b.packetID
}
