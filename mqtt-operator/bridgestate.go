package main

// The operator's connection to each managed Broker that runs a bridge.
// Mosquitto publishes the state of each bridge as a retained message on
// the topic that the bridge's notification_topic names: 0 when an
// attempt to connect starts, 1 when the connection opens, and 0 when it
// closes. The operator subscribes to $SYS/broker/bridges/+/state. The
// message is retained, so the subscription delivers the current state
// of each bridge first, and then each change. The operator does not
// read the state on a timer. Its timers are the clocks of external.go:
// the keep alive, and the wait before the next try after a failure.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"
)

// stateFilter is the topic filter of every bridge's state message.
const stateFilter = stateTopicPrefix + "+/state"

// stateClientIDPrefix starts the client identifier of the operator's
// connection, so the broker's log names the operator.
const stateClientIDPrefix = "mqtt-operator-"

// stateReport is what the operator last learned from a local Broker.
type stateReport struct {
	// attempted is true after the first try to connect finished.
	attempted bool
	// open is true after the session delivered every retained state.
	open bool
	// message says why the connection is closed.
	message string
	// states is the state of each connection that Mosquitto reported in
	// this session, by the connection's name.
	states map[string]bridgeState
}

// bridgeState is what Mosquitto reported for one connection.
type bridgeState struct {
	// payload is the last payload on the connection's state topic.
	payload string
	// opened is true after the payload 1 arrived in this session. A 0
	// before it is an attempt to connect, and a 0 after it is a closed
	// connection.
	opened bool
}

// stateConnector keeps one connection to each local Broker.
type stateConnector struct {
	// clientID identifies each connection to a broker. Mosquitto
	// disconnects a client when another client connects with its
	// identifier, and no setting of Mosquitto 2.1.4 ties an identifier
	// to a certificate. So the identifier ends with 128 random bits,
	// new for each connector, and it is in no status or log line that a
	// client of the broker can read.
	clientID string
	dial     dialFunc
	// identity answers the operator's certificate and the CAs to check
	// a broker's certificate against.
	identity func(now time.Time) (tls.Certificate, *x509.CertPool, error)
	// changed wakes the pass after a report changed.
	changed func()

	mutex   sync.Mutex
	running map[string]*stateConnection
}

// stateConnection is the goroutine of one local Broker at one address.
type stateConnection struct {
	uid     string
	address string
	cancel  context.CancelFunc
	done    chan struct{}
	report  stateReport
	// available is whether the Broker's StatefulSet had an available
	// pod at the last pass.
	available bool
	// wake ends the wait before the next try.
	wake chan struct{}
}

// stableSession is how long a session stays open before the wait after
// it starts again from firstWait. A broker that closes each session at
// once gets the growing wait of a broker that refuses, as the operators
// skill asks of a watch that closes within a second.
const stableSession = time.Second

func newStateConnector(dial dialFunc, identity func(time.Time) (tls.Certificate, *x509.CertPool, error)) *stateConnector {
	return &stateConnector{clientID: stateClientIDPrefix + rand.Text(), dial: dial, identity: identity,
		running: map[string]*stateConnection{}}
}

// follow starts a connection to each local Broker that has none at its
// address, and stops each connection whose Broker runs no bridge now.
// It returns after each stopped goroutine has returned. available names
// each local Broker whose StatefulSet has an available pod. When one
// becomes available, its connection tries again at once, because the
// broker that refused the last try is likely back.
func (c *stateConnector) follow(ctx context.Context, locals map[string]*broker, available map[string]bool) {
	c.mutex.Lock()
	var stopped []*stateConnection
	for key, running := range c.running {
		b, keep := locals[key]
		if keep && string(b.UID) == running.uid && addressOf(b) == running.address {
			if available[key] && !running.available {
				poke(running.wake)
			}
			running.available = available[key]
			continue
		}
		running.cancel()
		stopped = append(stopped, running)
		delete(c.running, key)
	}
	for key, b := range locals {
		if _, running := c.running[key]; running {
			continue
		}
		connectionCtx, cancel := context.WithCancel(ctx)
		started := &stateConnection{uid: string(b.UID), address: addressOf(b), cancel: cancel, done: make(chan struct{}),
			available: available[key], wake: make(chan struct{}, 1)}
		c.running[key] = started
		go func() {
			defer close(started.done)
			c.keep(connectionCtx, key, started.address, started.wake)
		}()
	}
	c.mutex.Unlock()
	for _, running := range stopped {
		<-running.done
	}
}

// stop ends every connection and waits for its goroutine.
func (c *stateConnector) stop() {
	c.follow(context.Background(), nil, nil)
}

// report answers the last report of a local Broker. A Broker with no
// connection has the empty report.
func (c *stateConnector) report(key string) stateReport {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	running, found := c.running[key]
	if !found {
		return stateReport{}
	}
	return running.report
}

// update changes the report of a connection that still runs, and wakes
// the pass when the report changed.
func (c *stateConnector) update(key, address string, change func(*stateReport)) {
	c.mutex.Lock()
	running, found := c.running[key]
	changed := false
	if found && running.address == address {
		next := running.report
		next.states = make(map[string]bridgeState, len(running.report.states))
		for connection, state := range running.report.states {
			next.states[connection] = state
		}
		change(&next)
		if len(next.states) == 0 {
			next.states = nil
		}
		changed = !reflect.DeepEqual(running.report, next)
		running.report = next
	}
	c.mutex.Unlock()
	if changed {
		c.changed()
	}
}

// keep connects to the local Broker, subscribes, and connects again
// after a wait when the connection fails, until ctx ends. The wait
// doubles from firstWait to longestWait while the tries fail, and it
// starts from firstWait again after a session that stayed open, or when
// wake ends it. A wake that arrives during a try stays in its channel,
// so the next try starts as soon as that one fails. A try that dials
// the address of the deleted pod gets no answer, and connectTimeout
// ends it within 5 seconds, so the wake does not cancel the try. A
// cancel would also end a try that the new pod was about to answer.
func (c *stateConnector) keep(ctx context.Context, key, address string, wake <-chan struct{}) {
	wait := firstWait
	for ctx.Err() == nil {
		session, err := c.open(ctx, address)
		if err != nil {
			c.update(key, address, func(r *stateReport) {
				*r = stateReport{attempted: true, message: err.Error()}
			})
		} else {
			// A new session receives every retained state again, so the
			// states of the last session are dropped. The retained
			// states go into the report in one update, so no pass reads
			// a session that has delivered only some of them.
			c.update(key, address, func(r *stateReport) {
				*r = stateReport{attempted: true, open: true, states: map[string]bridgeState{}}
				for _, retained := range session.retained {
					record(r, retained)
				}
			})
			opened := time.Now()
			err := session.hold(ctx, func(p packet) {
				c.update(key, address, func(r *stateReport) { record(r, p) })
			})
			if ctx.Err() != nil {
				return
			}
			c.update(key, address, func(r *stateReport) {
				*r = stateReport{attempted: true, message: fmt.Sprintf("the connection to %s closed: %v", address, err)}
			})
			if time.Since(opened) >= stableSession {
				wait = firstWait
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			wait = min(wait*2, longestWait)
		case <-wake:
			wait = firstWait
		}
	}
}

// record adds a state message to a report, and ignores each other
// packet.
func record(r *stateReport, p packet) {
	if p.kind != packetPublish {
		return
	}
	topic, payload, err := publishOf(p)
	connection, found := strings.CutPrefix(topic, stateTopicPrefix)
	connection, isState := strings.CutSuffix(connection, "/state")
	if err != nil || !found || !isState {
		return
	}
	state := r.states[connection]
	state.payload = string(payload)
	state.opened = state.opened || state.payload == "1"
	r.states[connection] = state
}

// open connects with the operator's certificate, sends CONNECT, and
// subscribes to the state of every bridge.
func (c *stateConnector) open(ctx context.Context, address string) (*stateSession, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" || parsed.Port() == "" {
		return nil, fmt.Errorf("the Broker's address %q has no host and port", address)
	}
	certificate, roots, err := c.identity(time.Now())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	conn, err := c.dial.connect(ctx, parsed.Host)
	if err != nil {
		return nil, fmt.Errorf("dialing %s: %w", address, err)
	}
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, fmt.Errorf("dialing %s: %w", address, err)
	}
	secured := tls.Client(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, RootCAs: roots,
		ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12})
	if err := secured.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("the TLS handshake with %s: %w", address, err)
	}
	s, err := subscribe(secured, c.clientID)
	if err != nil {
		secured.Close()
		return nil, fmt.Errorf("subscribing to %s on %s: %w", stateFilter, address, err)
	}
	return s, nil
}

// stateSession is a session that subscribed, with the retained state
// messages that the subscription delivered.
type stateSession struct {
	*session
	retained []packet
}

// subscribe sends CONNECT, SUBSCRIBE, and PINGREQ, reads their answers,
// and clears the deadline of the handshake.
//
// MQTT marks no end of the retained messages of a subscription, and a
// pass that reads the report before they all arrive writes Connecting
// for each bridge, and then Connected again. Mosquitto 2.1.4 handles the
// packets of a client in order. handle__subscribe in
// src/handle_subscribe.c writes the SUBACK, and when the socket takes
// the SUBACK whole, it writes the retained messages before it returns.
// So the PINGRESP that answers the PINGREQ after the SUBSCRIBE arrives
// after the last retained message. When the socket's buffer is full,
// Mosquitto writes the retained messages later, and the pass can read
// the session before them. MQTT 3.1.1 also lets a broker send a
// retained message before the SUBACK, so each PUBLISH up to the
// PINGRESP counts.
func subscribe(conn net.Conn, clientID string) (*stateSession, error) {
	s := &stateSession{session: &session{conn: conn, reader: bufio.NewReader(conn)}}
	if _, err := conn.Write(connectPacket(clientID, "", "", uint16(keepAlive/time.Second))); err != nil {
		return nil, err
	}
	answer, err := readPacket(s.reader)
	if err != nil {
		return nil, err
	}
	if err := connackRefusal(answer); err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(subscribePacket(stateFilter), pingPacket...)); err != nil {
		return nil, err
	}
	subscribed := false
	for {
		if answer, err = readPacket(s.reader); err != nil {
			return nil, err
		}
		switch {
		case answer.kind == packetPublish:
			s.retained = append(s.retained, answer)
		case answer.kind == packetPingresp && subscribed:
			return s, conn.SetDeadline(time.Time{})
		case answer.kind == packetPingresp:
			return nil, fmt.Errorf("the broker answered the PINGREQ before the SUBSCRIBE")
		default:
			if err := subackRefusal(answer); err != nil {
				return nil, err
			}
			subscribed = true
		}
	}
}
