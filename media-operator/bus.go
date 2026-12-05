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
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// busKeepalive is the keepalive interval in seconds that the client
// sends in CONNECT. The writer sends a PINGREQ when nothing has been
// written or nothing has been read for half of it. So the broker hears
// from the client within the interval, and the client hears from the
// broker at least once in each interval. When the write queue already
// holds busQueueDepth frames, a new frame is dropped, which QoS 0
// permits.
const (
	busKeepalive  = 30
	busQueueDepth = 64
)

// busSilenceLimit is how long the client waits for the CONNACK, and
// then for each later packet from the broker, before it closes the
// connection and dials again. A broker on a node that lost power sends
// no FIN and no RST, and without this limit the client would wait until
// the kernel stops retransmitting, about 15 minutes with the default
// tcp_retries2. MQTT 3.1.1 section 3.1.2.10 lets the server close a
// connection after one and a half keepalives with no packet from the
// client, and the client gives the broker the same time. The writer
// sends a PINGREQ at most one keepalive after the last packet that the
// client read, so a live broker has at least half a keepalive to send
// the PINGRESP.
const busSilenceLimit = busKeepalive * time.Second * 3 / 2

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
	clientID string
	// log receives a line when the client connects, and when an attempt
	// or a session fails for a cause other than the last one logged.
	log io.Writer
	// failing is the cause of the last failure that the client logged,
	// as failureCause returns it. It is empty before the first failure
	// and after each connect. Only Run's goroutine reads and writes it.
	failing   string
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
		log:        os.Stderr,
		will:       will,
		onConnect:  onConnect,
		handler:    handler,
		filters:    map[string]struct{}{},
		target:     target,
		retargeted: make(chan struct{}),
	}
	bus.network = func(ctx context.Context, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	bus.dial = bus.dialTarget
	return bus
}

// busClientID returns the MQTT client identifier of a pod's client:
// the role, the namespace, and the name of the object that the pod
// serves, joined with slashes, as in remote/den/tv-left. One broker
// serves every namespace, and when two clients connect with one
// identifier, the broker closes the older session (MQTT 3.1.1 section
// 3.1.4), so the two take the session from each other and the broker
// publishes the will of each at every takeover. A name is unique only in
// its namespace, so the identifier contains both. No Kubernetes name
// contains a slash, so the parts cannot run together, as den-tv and left
// would with a hyphen. Every client of the bus, in every component,
// follows this form.
func busClientID(role, namespace, name string) string {
	return role + "/" + namespace + "/" + name
}

// operatorDeployment is the name of the operator's Deployment.
const operatorDeployment = "media-operator"

// operatorClientID returns the client identifier of the operator's own
// client, in the operator's namespace. It names the Deployment and not
// the pod, so each copy of the operator connects under one identifier,
// and the Lease decides which copy holds the session.
func operatorClientID(namespace string) string {
	return busClientID("operator", namespace, operatorDeployment)
}

// busHandshakeTimeout bounds the TLS handshake, so a peer that accepts
// the connection and sends nothing does not hold the dial.
const busHandshakeTimeout = 30 * time.Second

// busConnectTimeout bounds the TCP connect, apart from the TLS
// handshake. A broker pod that is alive answers a SYN within
// milliseconds. A SYN to an address where nothing answers, such as a
// node that lost power, or a broker pod that was replaced while
// kube-proxy still sends its Service's traffic to the old pod, gets no
// answer, and the kernel retries it for about two minutes before the
// connect fails. Linux sends the SYN again 1 and 3 seconds after the
// first one, so in 5 seconds the client sends three SYNs, and a link
// that loses two of them still connects. After the limit, the client
// waits its backoff and dials again. The new dial has a new source
// port, so kube-proxy picks its endpoint from the Service's current
// endpoints.
const busConnectTimeout = 5 * time.Second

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
	connect, cancel := context.WithTimeout(ctx, busConnectTimeout)
	conn, err := b.network(connect, target.dial)
	cancel()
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
// about busMinBackoff, so a connection that drops after an hour
// reconnects quickly. After each attempt that got no CONNACK the wait
// doubles, up to busMaxBackoff, so a broker that is down does not get a
// tight reconnect loop. Each wait is jittered, as jitter says.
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
		connected, err := b.runSession(ctx, target, retargeted)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-retargeted:
			backoff = busMinBackoff
			continue
		default:
		}
		b.logFailure(target, connected, err)
		if connected {
			backoff = busMinBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-retargeted:
			backoff = busMinBackoff
			continue
		case <-time.After(jitter(backoff)):
		}
		if !connected {
			backoff *= 2
			if backoff > busMaxBackoff {
				backoff = busMaxBackoff
			}
		}
	}
}

// jitter returns a random wait between half of backoff and all of it.
// When a broker restarts, every client loses its connection at the same
// moment, and without the random part each one would dial again at the
// same moment after each wait. The lower half stays, so a broker that
// is down still gets at most one dial for each half backoff from a
// client.
func jitter(backoff time.Duration) time.Duration {
	half := backoff / 2
	return half + rand.N(backoff-half+1)
}

// logConnected writes the line of a connect.
func (b *Bus) logConnected(target *busTarget) {
	b.failing = ""
	fmt.Fprintf(b.log, "bus: connected to %s as %q\n", target.address, b.clientID)
}

// logFailure writes the line of a failed attempt or an ended session
// when its cause differs from the last one logged. A broker that is
// down, or that refuses the client's certificate, fails each attempt
// for the same cause, and the client logs it once and not at every
// retry. A connect clears the record, so the next failure logs again.
func (b *Bus) logFailure(target *busTarget, connected bool, err error) {
	if err == nil {
		return
	}
	cause := failureCause(connected, err)
	if cause == b.failing {
		return
	}
	b.failing = cause
	if connected {
		fmt.Fprintf(b.log, "bus: the connection to %s ended, and the client dials it again: %v\n", target.address, err)
		return
	}
	fmt.Fprintf(b.log, "bus: connecting to %s, and the client tries again until it connects: %v\n", target.address, err)
}

// failureCause names the cause of a failure by the innermost error of
// its chain. The outer errors of a TCP failure contain the client's
// port, which changes at each attempt, and the innermost error does not.
func failureCause(connected bool, err error) string {
	for inner := errors.Unwrap(err); inner != nil; inner = errors.Unwrap(inner) {
		err = inner
	}
	return fmt.Sprintf("%t %v", connected, err)
}

// runSession dials, sends CONNECT, and serves the connection until the
// reader or the writer fails, ctx ends, or retargeted closes. It returns
// true when the broker sent a CONNACK, and the error that ended the
// attempt or the session.
func (b *Bus) runSession(parent context.Context, target *busTarget, retargeted <-chan struct{}) (connected bool, err error) {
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
		return false, err
	}
	defer conn.Close()
	// Closing the connection ends a CONNECT that waits for its CONNACK,
	// so Retarget does not wait for a broker that sends nothing.
	defer context.AfterFunc(parent, func() { conn.Close() })()

	connect, err := encodeConnect(b.clientID, busKeepalive, b.will)
	if err != nil {
		return false, fmt.Errorf("encoding the CONNECT packet: %w", err)
	}
	// The deadline bounds the CONNECT's write as well as the wait for
	// the CONNACK, so a broker that reads nothing cannot hold the dial.
	if err := conn.SetDeadline(time.Now().Add(busSilenceLimit)); err != nil {
		return false, err
	}
	if _, err := conn.Write(connect); err != nil {
		return false, fmt.Errorf("sending the CONNECT packet: %w", err)
	}
	reader := bufio.NewReader(conn)
	// In TLS 1.3 the broker checks the client's certificate after the
	// client's handshake ends, so a refused certificate arrives here, as
	// an alert in place of the CONNACK.
	first, body, err := readWithin(conn, reader)
	if err != nil {
		return false, fmt.Errorf("waiting for the CONNACK: %w", err)
	}
	// The writer has no deadline. When the broker stops reading, the
	// reader's deadline ends the session, and the close ends the write.
	if err := conn.SetWriteDeadline(time.Time{}); err != nil {
		return false, err
	}
	if first&0xF0 != mqttConnack {
		return false, fmt.Errorf("the broker answered the CONNECT with the packet type 0x%02x, not a CONNACK", first&0xF0)
	}
	if err := parseConnack(body); err != nil {
		return false, err
	}
	b.logConnected(target)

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

	// lastRead is the time, in Unix nanoseconds, of the last packet that
	// readLoop read. The writer sends a PINGREQ when it is old.
	var lastRead atomic.Int64
	lastRead.Store(time.Now().UnixNano())
	var writing sync.WaitGroup
	var writeErr error
	writing.Add(1)
	go func() {
		defer writing.Done()
		// When the writer fails, cancel closes the connection, which
		// ends readLoop.
		defer cancel()
		writeErr = b.writeLoop(ctx, conn, out, &lastRead)
	}()

	// The SUBSCRIBE frames go on the queue before anything that
	// onConnect publishes, so the broker receives them first.
	b.resubscribe(out)
	if b.onConnect != nil {
		b.onConnect(b)
	}

	readErr := b.readLoop(conn, reader, &lastRead)
	cancel()
	writing.Wait()
	// A failed write closes the connection, and the read then fails
	// only because of that close, so the write's error is the cause.
	if writeErr != nil {
		return true, writeErr
	}
	return true, readErr
}

// readWithin reads one packet, and fails when none arrives within
// busSilenceLimit.
func readWithin(conn net.Conn, reader *bufio.Reader) (byte, []byte, error) {
	if err := conn.SetReadDeadline(time.Now().Add(busSilenceLimit)); err != nil {
		return 0, nil, err
	}
	first, body, err := readPacket(reader)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return 0, nil, fmt.Errorf("the broker sent no packet for %v: %w", busSilenceLimit, err)
	}
	return first, body, err
}

// writeLoop is the only writer of conn. It sends each queued frame and
// the PINGREQ of the keepalive. It returns the error of a failed write,
// and nil when ctx ends.
func (b *Bus) writeLoop(ctx context.Context, conn net.Conn, out <-chan []byte, lastRead *atomic.Int64) error {
	idle := time.Duration(busKeepalive) * time.Second / 2
	ticker := time.NewTicker(idle)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case frame := <-out:
			if _, err := conn.Write(frame); err != nil {
				return fmt.Errorf("writing a packet: %w", err)
			}
			last = time.Now()
		case <-ticker.C:
			// A client that publishes often writes no PINGREQ for the
			// broker's sake, but it still needs a PINGRESP to learn that
			// the broker is there, because a QoS 0 PUBLISH gets no
			// answer.
			heard := time.Unix(0, lastRead.Load())
			if time.Since(last) >= idle || time.Since(heard) >= idle {
				if _, err := conn.Write(encodePingreq()); err != nil {
					return fmt.Errorf("writing a PINGREQ: %w", err)
				}
				last = time.Now()
			}
		}
	}
}

// readLoop passes each inbound PUBLISH to retainedHandler or handler
// until a read fails, and returns the error of that read. It ignores
// every other packet, because a client that subscribes at QoS 0 has
// nothing to do with a SUBACK or a PINGRESP except to note that the
// broker sent it.
func (b *Bus) readLoop(conn net.Conn, reader *bufio.Reader, lastRead *atomic.Int64) error {
	for {
		first, body, err := readWithin(conn, reader)
		if err != nil {
			return err
		}
		lastRead.Store(time.Now().UnixNano())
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
