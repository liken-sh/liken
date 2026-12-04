package main

// The operator's connection to each managed Broker that runs a bridge.
// Mosquitto publishes the state of each bridge as a retained message on
// the topic that the bridge's notification_topic names: 1 when its
// connection opens, and 0 when it closes. The operator subscribes to
// $SYS/broker/bridges/+/state. The message is retained, so the
// subscription delivers the current state of each bridge first, and
// then each change. The operator does not read the state on a timer.
// Its timers are the clocks of external.go: the keep alive, and the
// wait before the next try after a failure.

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
	open      bool
	// message says why the connection is closed.
	message string
	// states is the last payload on the state topic of each
	// connection, by the connection's name.
	states map[string]string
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
}

func newStateConnector(dial dialFunc, identity func(time.Time) (tls.Certificate, *x509.CertPool, error)) *stateConnector {
	return &stateConnector{clientID: stateClientIDPrefix + rand.Text(), dial: dial, identity: identity,
		running: map[string]*stateConnection{}}
}

// follow starts a connection to each local Broker that has none at its
// address, and stops each connection whose Broker runs no bridge now.
// It returns after each stopped goroutine has returned.
func (c *stateConnector) follow(ctx context.Context, locals map[string]*broker) {
	c.mutex.Lock()
	var stopped []*stateConnection
	for key, running := range c.running {
		b, keep := locals[key]
		if keep && string(b.UID) == running.uid && addressOf(b) == running.address {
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
		started := &stateConnection{uid: string(b.UID), address: addressOf(b), cancel: cancel, done: make(chan struct{})}
		c.running[key] = started
		go func() {
			defer close(started.done)
			c.keep(connectionCtx, key, started.address)
		}()
	}
	c.mutex.Unlock()
	for _, running := range stopped {
		<-running.done
	}
}

// stop ends every connection and waits for its goroutine.
func (c *stateConnector) stop() {
	c.follow(context.Background(), nil)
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
		next.states = make(map[string]string, len(running.report.states))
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
// after a wait when the connection fails, until ctx ends.
func (c *stateConnector) keep(ctx context.Context, key, address string) {
	wait := firstWait
	for ctx.Err() == nil {
		opened := time.Now()
		session, err := c.open(ctx, address)
		if err != nil {
			c.update(key, address, func(r *stateReport) {
				*r = stateReport{attempted: true, message: err.Error()}
			})
		} else {
			// A new session receives every retained state again, so the
			// states of the last session are dropped.
			c.update(key, address, func(r *stateReport) { *r = stateReport{attempted: true, open: true} })
			deliver := func(p packet) {
				if p.kind != packetPublish {
					return
				}
				topic, payload, err := publishOf(p)
				connection, found := strings.CutPrefix(topic, stateTopicPrefix)
				connection, isState := strings.CutSuffix(connection, "/state")
				if err != nil || !found || !isState {
					return
				}
				c.update(key, address, func(r *stateReport) { r.states[connection] = string(payload) })
			}
			for _, early := range session.early {
				deliver(early)
			}
			err := session.hold(ctx, deliver)
			if ctx.Err() != nil {
				return
			}
			c.update(key, address, func(r *stateReport) {
				*r = stateReport{attempted: true, message: fmt.Sprintf("the connection to %s closed: %v", address, err)}
			})
			if time.Since(opened) > longestWait {
				wait = firstWait
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, longestWait)
	}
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
	conn, err := c.dial(ctx, "tcp", parsed.Host)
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

// stateSession is a session that subscribed, with the packets that
// arrived before the SUBACK.
type stateSession struct {
	*session
	early []packet
}

// subscribe sends CONNECT and SUBSCRIBE, reads their answers, and
// clears the deadline of the handshake. A broker can send a retained
// message before the SUBACK, so subscribe keeps each PUBLISH that
// arrives first.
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
	if _, err := conn.Write(subscribePacket(stateFilter)); err != nil {
		return nil, err
	}
	for {
		if answer, err = readPacket(s.reader); err != nil {
			return nil, err
		}
		if answer.kind != packetPublish {
			break
		}
		s.early = append(s.early, answer)
	}
	if err := subackRefusal(answer); err != nil {
		return nil, err
	}
	return s, conn.SetDeadline(time.Time{})
}
