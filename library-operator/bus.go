package main

// The bus client is one live connection to the broker, with a
// reader, a single writer, and a keepalive timer, and it reconnects
// with backoff whenever any of the three fails. Every mode of this
// operator that speaks to the broker holds one Bus and lets it manage
// the connection, so no caller writes the socket directly.
//
// All writes go through one goroutine and one channel, because two
// goroutines writing one TCP connection would interleave their bytes
// and corrupt a packet. A publish or a subscribe from any goroutine
// enqueues a finished frame, and the writer sends it.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The keepalive the client asks the broker for, and the queue the
// writer drains. The client sends a PINGREQ when it has written nothing
// or read nothing for half the keepalive. So the broker never reaches
// the keepalive without hearing from the client, and a broker that is
// alive sends the client a packet at least that often. The queue is
// bounded. Publish drops a frame that would overflow it, which is
// correct at QoS 0 for a caller that publishes again on a later pass,
// and PublishWait waits for room, for a caller that publishes once.
//
// A frame in the queue is lost when the session ends before the writer
// sends it, so a longer queue loses more frames at each disconnect. A
// caller that sends a burst waits for room instead.
const (
	busKeepalive  = 30
	busQueueDepth = 64
)

// busSilenceLimit is how long the client waits for a packet from the
// broker before it closes the connection and dials again. A broker on a
// node that lost power, or behind a network partition, sends no FIN and
// no RST. A read on its connection then blocks until the kernel stops
// retransmitting, which takes about 15 minutes with Linux's default
// tcp_retries2. MQTT 3.1.1 section 3.1.2.10 says that a client closes
// the connection when no PINGRESP arrives in a reasonable time.
//
// The limit is one and a half keepalives, 45 seconds, which is the limit
// that section 3.1.2.10 gives the broker for a silent client. The client
// pings after half a keepalive with nothing read, so the broker has a
// whole keepalive to answer the PINGREQ. rumqttc, the client of the
// media browser, closes the connection when a PINGREQ is still
// unanswered at the next keepalive, which is up to two keepalives after
// the broker's last packet.
const busSilenceLimit = time.Duration(busKeepalive) * time.Second * 3 / 2

// The reconnect backoff bounds. The client waits busMinBackoff after
// the first failure and doubles the wait up to busMaxBackoff, so a
// broker that is down does not become a tight reconnect loop. Each wait
// is a random time between half the backoff and the whole backoff.
// When the broker restarts, every client loses its connection at the
// same moment, and without the random part they would all dial again
// at the same moments.
const (
	busMinBackoff = time.Second
	busMaxBackoff = 30 * time.Second
)

// jittered answers a random wait between half the backoff and the whole
// backoff.
func jittered(backoff time.Duration) time.Duration {
	return backoff/2 + rand.N(backoff/2)
}

// busHandler receives one inbound message's topic and payload. The Bus
// calls it on the reader goroutine, so a handler that blocks holds up
// every later message on the connection.
type busHandler func(topic string, payload []byte)

// busWill is the MQTT Last Will the client names at connect time. The
// broker publishes it on any disconnect the client does not make
// cleanly, which is how a killed pod's status is marked offline.
type busWill struct {
	Topic    string
	Payload  []byte
	Retained bool
}

// Bus holds the connection's parts and the state that outlives one
// connection: the remembered subscriptions and the packet identifier
// counter. out is the current connection's write queue, or nil while
// disconnected, and ended closes when that connection's session ends.
// The mutex guards both and the fields around them.
type Bus struct {
	clientID  string
	will      *busWill
	onConnect func(*Bus)
	handler   busHandler
	dial      func(context.Context) (net.Conn, error)
	// target is the operator's Broker, whose address can change while
	// the client runs. A pod's client has none, because the operator
	// replaces a long-lived pod when the address changes.
	target busTarget
	// log receives a line when the client cannot connect, when the
	// reason changes, and when it connects again. failure is the reason
	// of the last such line, and it is empty while the client is
	// connected. Only the goroutine of Run reads and writes failure.
	log     io.Writer
	failure string

	mutex    sync.Mutex
	filters  map[string]struct{}
	out      chan []byte
	ended    <-chan struct{}
	packetID uint16
}

// busClientID is the MQTT client identifier of a client of this
// operator: its role, the namespace, and the name of the object that it
// serves, joined with slashes, as in report/media/media. One broker
// serves every namespace. When two clients connect with one identifier,
// the broker closes the older session (MQTT 3.1.1 section 3.1.4), so the
// two take the session from each other, and the broker publishes the
// will of each at every takeover. A name is unique only in its
// namespace, so the identifier contains both. No Kubernetes name
// contains a slash, so the parts cannot run together the way den-tv and
// left, or den and tv-left, do with a hyphen. Every client of the bus,
// in every component, follows this form.
func busClientID(role, namespace, name string) string {
	return role + "/" + namespace + "/" + name
}

// busTarget is a broker address that can change while a client runs.
// current answers the address, which is empty while the Broker has none,
// and a channel that closes at the next change.
type busTarget interface {
	current() (address string, changed <-chan struct{})
}

// newBus builds a client that dials the broker URL, with the certificate
// and the CA at a pod's fixed paths (brokerdial.go). The address, the
// client identifier, the will, the connect callback, and the inbound
// handler are fixed for the client's life; the connection they drive is
// not.
func newBus(address, clientID string, will *busWill, onConnect func(*Bus), handler busHandler) *Bus {
	return &Bus{
		clientID:  clientID,
		will:      will,
		onConnect: onConnect,
		handler:   handler,
		filters:   map[string]struct{}{},
		dial:      podBrokerDialer(address).dial,
		log:       os.Stderr,
	}
}

// Run holds the connection open until ctx ends. It dials, connects,
// and serves one session, then waits a backoff and dials again. A
// session that reached a CONNACK resets the backoff to its floor, so a
// connection that drops after an hour reconnects at once, while a
// broker that never answers is retried ever more slowly.
//
// A client with a target dials only while the target has an address. A
// change of the target ends the session and the wait, and the client
// dials the new address at once.
func (b *Bus) Run(ctx context.Context) {
	backoff := busMinBackoff
	for ctx.Err() == nil {
		var changed <-chan struct{}
		if b.target != nil {
			var address string
			address, changed = b.target.current()
			if address == "" {
				select {
				case <-ctx.Done():
					return
				case <-changed:
					backoff = busMinBackoff
					continue
				}
			}
		}
		connected, err := b.runSessionUntil(ctx, changed)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			b.reportFailure(connected, err)
		}
		if connected {
			backoff = busMinBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			backoff = busMinBackoff
			continue
		case <-time.After(jittered(backoff)):
		}
		if !connected {
			backoff *= 2
			if backoff > busMaxBackoff {
				backoff = busMaxBackoff
			}
		}
	}
}

// reportFailure writes a line for a session that failed or ended, unless
// the last line gave the same reason. So a broker that stays down writes
// one line, and not one line for each retry.
func (b *Bus) reportFailure(connected bool, err error) {
	reason := failureReason(err)
	if reason == b.failure {
		return
	}
	b.failure = reason
	if connected {
		fmt.Fprintf(b.log, "library.liken.sh: the MQTT client %q lost its connection to the broker, and connects again: %s\n",
			b.clientID, reason)
		return
	}
	fmt.Fprintf(b.log, "library.liken.sh: the MQTT client %q cannot connect to the broker, and tries again: %s\n",
		b.clientID, reason)
}

// reportConnected writes a line when the client connects after a line
// about a failure.
func (b *Bus) reportConnected() {
	if b.failure == "" {
		return
	}
	b.failure = ""
	fmt.Fprintf(b.log, "library.liken.sh: the MQTT client %q connected to the broker again\n", b.clientID)
}

// failureReason is the text of an error with the local address of a
// connection removed. The kernel picks a new local port for each
// connection, so with the port in it, every retry would give a new
// reason.
func failureReason(err error) string {
	text := err.Error()
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Source != nil {
		remote := *operation
		remote.Source = nil
		text = strings.Replace(text, operation.Error(), remote.Error(), 1)
	}
	return text
}

// runSessionUntil serves one session, and ends it when changed closes. A
// nil channel never closes.
func (b *Bus) runSessionUntil(parent context.Context, changed <-chan struct{}) (bool, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		select {
		case <-changed:
			cancel()
		case <-ctx.Done():
		}
	}()
	return b.runSession(ctx)
}

// runSession dials, completes the CONNECT handshake, and serves the
// connection until its reader or writer fails. It answers whether the
// handshake reached a CONNACK, which is what tells Run to reset the
// backoff, and why the session ended. The reason is nil when parent
// ended the session.
func (b *Bus) runSession(parent context.Context) (connected bool, ended error) {
	conn, err := b.dial(parent)
	if err != nil {
		return false, unlessEnded(parent, err)
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// The wait for the CONNACK and the reader each block in Read until
	// the broker writes, the connection closes, or the read deadline
	// passes. Closing the connection when the session ends unblocks
	// them, so a Lease handover or a shutdown does not wait for the
	// rest of busHandshakeTimeout.
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	reader, err := b.connect(conn)
	if err != nil {
		return false, unlessEnded(parent, err)
	}
	b.reportConnected()

	out := make(chan []byte, busQueueDepth)
	b.mutex.Lock()
	b.out, b.ended = out, ctx.Done()
	b.mutex.Unlock()
	defer func() {
		b.mutex.Lock()
		b.out, b.ended = nil, nil
		b.mutex.Unlock()
	}()

	// heard is the time of the last packet from the broker, in Unix
	// nanoseconds. The reader sets it, and the writer reads it to decide
	// when to ping.
	var heard atomic.Int64
	heard.Store(time.Now().UnixNano())
	var writing sync.WaitGroup
	var written error
	writing.Add(1)
	go func() {
		defer writing.Done()
		// A write failure ends the session, so the reader stops too.
		defer cancel()
		written = b.writeLoop(ctx, conn, out, &heard)
	}()

	// The remembered subscriptions go out first, so the broker is
	// delivering again before onConnect re-publishes any retained
	// state.
	b.resubscribe(out)
	if b.onConnect != nil {
		b.onConnect(b)
	}

	err = b.readLoop(conn, reader, &heard)
	cancel()
	writing.Wait()
	// When the writer fails first, it closes the connection, and the
	// reader's error only says that the connection is closed.
	if written != nil {
		err = written
	}
	return true, unlessEnded(parent, err)
}

// connect sends the CONNECT packet and reads the CONNACK. A deadline
// bounds both, so a broker that accepts the connection and sends nothing
// does not hold the client.
func (b *Bus) connect(conn net.Conn) (*bufio.Reader, error) {
	conn.SetDeadline(time.Now().Add(busHandshakeTimeout))
	packet, err := encodeConnect(b.clientID, busKeepalive, b.will)
	if err != nil {
		return nil, fmt.Errorf("encoding the CONNECT packet: %w", err)
	}
	if _, err := conn.Write(packet); err != nil {
		return nil, fmt.Errorf("sending the CONNECT packet: %w", err)
	}
	reader := bufio.NewReader(conn)
	first, body, err := readPacket(reader)
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return nil, fmt.Errorf("the broker sent no CONNACK within %v", busHandshakeTimeout)
	case err != nil:
		return nil, fmt.Errorf("reading the CONNACK: %w", err)
	case first&0xF0 != mqttConnack:
		return nil, fmt.Errorf("the broker answered the CONNECT with a packet of type %#x, want a CONNACK", first&0xF0)
	}
	if err := parseConnack(body); err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return reader, nil
}

// unlessEnded answers nil when the context ended, because the error then
// says only that the client closed its own connection.
func unlessEnded(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// writeLoop is the one goroutine that writes the connection. It sends
// each queued frame. When no frame has gone out for half the keepalive,
// or no packet has come in for half the keepalive, it sends a PINGREQ.
// So the broker hears from the client before the keepalive elapses, and
// the broker's PINGRESP keeps the reader within busSilenceLimit.
func (b *Bus) writeLoop(ctx context.Context, conn net.Conn, out <-chan []byte, heard *atomic.Int64) error {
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
				return fmt.Errorf("writing to the broker: %w", err)
			}
			last = time.Now()
		case <-ticker.C:
			now := time.Now()
			if now.Sub(last) >= idle || now.Sub(time.Unix(0, heard.Load())) >= idle {
				if _, err := conn.Write(encodePingreq()); err != nil {
					return fmt.Errorf("writing to the broker: %w", err)
				}
				last = now
			}
		}
	}
}

// readLoop reads whole packets and delivers each inbound PUBLISH to the
// handler. Any read error ends the loop and the session, and so does
// busSilenceLimit with no packet.
//
// A PINGRESP needs no handling, because the read of any packet already
// shows that the broker is alive. A SUBACK is checked: a refused
// subscription is a reader that receives nothing for the life of the
// session, and the line in the pod log is the only sign of it.
func (b *Bus) readLoop(conn net.Conn, reader *bufio.Reader, heard *atomic.Int64) error {
	for {
		conn.SetReadDeadline(time.Now().Add(busSilenceLimit))
		first, body, err := readPacket(reader)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return fmt.Errorf("the broker sent nothing for %v, so the client closed the connection", busSilenceLimit)
		}
		if err != nil {
			return fmt.Errorf("reading from the broker: %w", err)
		}
		heard.Store(time.Now().UnixNano())
		switch first & 0xF0 {
		case mqttPublish:
			topic, payload, ok := parsePublish(body)
			if ok && b.handler != nil {
				b.handler(topic, payload)
			}
		case mqttSuback:
			if err := parseSuback(body); err != nil {
				fmt.Fprintf(b.log, "%v\n", err)
			}
		}
	}
}

// Publish enqueues a QoS 0 PUBLISH from any goroutine. While the client
// is disconnected the queue does not exist and the publish is dropped,
// which is correct at QoS 0: a caller re-publishes its retained state
// from onConnect, so the broker holds the current value again within
// the reconnect. A message too long for one packet is refused with a
// line in the pod log, because the broker would close the connection
// on the malformed packet and drop every publish queued behind it.
//
// The answer is whether the frame reached the queue. A caller that skips
// a payload it already published records the payload only on true, so a
// frame dropped on a full queue goes out again on its next try.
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

// errBusDisconnected is the answer of PublishWait while the client has
// no session with the broker, and when the session ends during the wait.
var errBusDisconnected = errors.New("the bus has no connection to the broker")

// PublishWait enqueues a QoS 0 PUBLISH and waits for room in the write
// queue when the queue is full. It is for a caller that publishes a
// message once and has no later pass that publishes it again: a play
// that is not retained, or the clear of a topic whose object is about to
// go. Publish would drop such a message on a full queue, and nothing
// would send it again.
//
// The wait ends with an error when ctx ends, and at once when the client
// has no session or the session ends, because the queue of a session
// that ended is never written. A nil answer says that the frame is in
// the queue of a live session. The frame is still lost if that session
// ends before the writer sends it.
func (b *Bus) PublishWait(ctx context.Context, topic string, payload []byte, retained bool) error {
	b.mutex.Lock()
	out, ended := b.out, b.ended
	b.mutex.Unlock()
	if out == nil {
		return errBusDisconnected
	}
	frame, err := encodePublish(topic, payload, retained)
	if err != nil {
		return fmt.Errorf("publishing to %s: %w", topic, err)
	}
	select {
	case out <- frame:
		return nil
	case <-ended:
		return errBusDisconnected
	case <-ctx.Done():
		return fmt.Errorf("the bus's write queue stayed full: %w", ctx.Err())
	}
}

// Session answers with a channel that closes when the current session
// ends, or with a closed channel while the client has no session. A
// caller that must send a whole run on one session reads it before the
// run and after it.
func (b *Bus) Session() <-chan struct{} {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if b.ended == nil {
		return closedSession
	}
	return b.ended
}

// closedSession is the answer of Session while the client has no session.
var closedSession = func() <-chan struct{} {
	closed := make(chan struct{})
	close(closed)
	return closed
}()

// Subscribe remembers the filter and sends it if the client is
// connected. The remembered set is what runSession re-sends on every
// reconnect, so a subscription outlives the connection it was made on.
// A filter too long for one packet is refused with a line in the pod
// log and is not remembered, so every remembered filter encodes.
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

// resubscribe sends every remembered filter on a fresh connection. The
// filters go out in sorted order so the frames a reconnect writes are
// the same every time, which keeps a test deterministic.
func (b *Bus) resubscribe(out chan<- []byte) {
	b.mutex.Lock()
	filters := make([]string, 0, len(b.filters))
	for filter := range b.filters {
		filters = append(filters, filter)
	}
	frames := make([][]byte, 0, len(filters))
	sort.Strings(filters)
	for _, filter := range filters {
		// Subscribe remembers only a filter that encodes, so this
		// refuses none in practice.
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

// nextPacketID hands out the identifier a SUBSCRIBE carries and its
// SUBACK echoes. It skips zero, which the protocol reserves. The caller
// holds the mutex.
func (b *Bus) nextPacketID() uint16 {
	b.packetID++
	if b.packetID == 0 {
		b.packetID = 1
	}
	return b.packetID
}
