package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// A broker on a node that lost power, or behind a network partition,
// sends no FIN and no RST. The client's PINGREQs then go unanswered,
// and MQTT 3.1.1 section 3.1.2.10 says the client closes the connection
// when no PINGRESP arrives in a reasonable time. Until the client does,
// the kernel retransmits for about 15 minutes (tcp_retries2).
func TestBusRedialsWhenTheBrokerStopsAnsweringPings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silentNear, silentFar := net.Pipe()
		liveNear, liveFar := net.Pipe()
		t.Cleanup(func() {
			for _, conn := range []net.Conn{silentNear, silentFar, liveNear, liveFar} {
				conn.Close()
			}
		})
		go func() {
			if _, _, err := readPacket(bufio.NewReader(silentFar)); err != nil {
				return
			}
			silentFar.Write([]byte{mqttConnack, 0x02, 0x00, 0x00})
			io.Copy(io.Discard, silentFar)
		}()
		newFakeBroker(liveFar)

		conns := make(chan net.Conn, 2)
		conns <- silentNear
		conns <- liveNear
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
		select {
		case <-connected:
		case <-time.After(2 * busKeepalive * time.Second):
			t.Fatalf("the client kept the silent connection for %d s and never dialed again", 2*busKeepalive)
		}
	})
}

// A peer that accepts the TCP connection and never answers the
// ClientHello holds a pod's dial for the life of the pod, because a
// pod's client has no target to change and its context ends only at
// shutdown. media-operator bounds the same handshake with
// busHandshakeTimeout.
func TestADialGivesUpOnAPeerThatNeverAnswersTheHandshake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		go io.Copy(io.Discard, far)
		authority := newBrokerAuthority(t)
		files := writeClientFiles(t, authority, "system:serviceaccount:house:library-client")
		dialer := files.dialer("mqtts://bus.liken-system.svc", func(context.Context, string) (net.Conn, error) {
			return near, nil
		})

		ended := make(chan error, 1)
		go func() {
			_, err := dialer.dial(context.Background())
			ended <- err
		}()
		select {
		case <-ended:
		case <-time.After(10 * time.Minute):
			near.Close()
			<-ended
			t.Fatal("the TLS handshake with a silent peer was still waiting after 10 minutes")
		}
	})
}

// A pod whose certificate the broker refuses, or whose CA does not
// match the broker's, retries forever. The pod log is the only place a
// person can see why, so each failed dial writes a line, as
// media-operator's bus.go does.
func TestBusLogsWhyADialFailed(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = log
	t.Cleanup(func() { os.Stderr = saved })

	synctest.Test(t, func(t *testing.T) {
		attempted := make(chan struct{}, 1)
		bus := newBus("pipe", "library-operator", nil, nil, nil)
		bus.dial = func(context.Context) (net.Conn, error) {
			select {
			case attempted <- struct{}{}:
			default:
			}
			return nil, errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority")
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go bus.Run(ctx)
		<-attempted
		synctest.Wait()
	})

	written, _ := os.ReadFile(log.Name())
	if len(written) == 0 {
		t.Error("the client wrote nothing to stderr about a dial that failed with a certificate error")
	}
}

// A client that publishes all the time writes before the keepalive ever
// asks for a PINGREQ. It still pings when it has read nothing for half
// the keepalive, so a broker that is alive answers before
// busSilenceLimit, and the client keeps the connection.
func TestBusKeepsABusyConnectionToABrokerThatAnswersPings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		session, started := bus.Session(), time.Now()

		for range 4 * busKeepalive / 5 {
			time.Sleep(5 * time.Second)
			bus.Publish("liken/library/busy", []byte("on"), false)
			select {
			case <-brokers[0].pubs:
			case <-session:
				t.Fatalf("the client closed the connection after %s, want it kept, because the broker answers each PINGREQ",
					time.Since(started))
			}
		}
	})
}

// A broker that accepts the connection and never sends a CONNACK holds
// the client for busHandshakeTimeout and no longer.
func TestBusGivesUpOnABrokerThatSendsNoCONNACK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silentNear, silentFar := net.Pipe()
		liveNear, liveFar := net.Pipe()
		t.Cleanup(func() {
			for _, conn := range []net.Conn{silentNear, silentFar, liveNear, liveFar} {
				conn.Close()
			}
		})
		go io.Copy(io.Discard, silentFar)
		newFakeBroker(liveFar)
		conns := make(chan net.Conn, 2)
		conns <- silentNear
		conns <- liveNear
		connected := make(chan *Bus, 1)
		bus := newBus("pipe", "library-operator", nil, func(b *Bus) { connected <- b }, nil)
		bus.log = io.Discard
		bus.dial = func(context.Context) (net.Conn, error) { return <-conns, nil }
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		started := time.Now()
		go bus.Run(ctx)

		waitForConnect(t, connected)

		if waited := time.Since(started); waited > busHandshakeTimeout+busMinBackoff {
			t.Errorf("connected to the second broker after %s, want at most %s", waited, busHandshakeTimeout+busMinBackoff)
		}
	})
}

// The operator gives the bus a few seconds to end when it steps down
// from the Lease or shuts down. A client that waits for a CONNACK when
// its context ends stops waiting at once, and does not hold the
// operator for the rest of busHandshakeTimeout.
func TestBusStopsWaitingForTheCONNACKWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		// The broker reads the CONNECT and sends nothing.
		go io.Copy(io.Discard, far)
		dialed := make(chan struct{})
		bus := newBus("pipe", "operator/liken-system/library-operator", nil, nil, nil)
		bus.log = io.Discard
		bus.dial = func(context.Context) (net.Conn, error) {
			close(dialed)
			return near, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			bus.Run(ctx)
			close(done)
		}()
		<-dialed
		synctest.Wait()
		cancel()
		synctest.Wait()

		select {
		case <-done:
		default:
			t.Fatal("Run was still waiting for the CONNACK after its context ended")
		}
	})
}

// A broker that stays down writes one line for each reason, and not one
// line for each retry. The local port of a connection changes at each
// retry, so it is not part of the reason. When the client connects
// again, it writes a line that says so.
func TestBusLogsEachReasonOnceAndTheConnectionAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe()
		t.Cleanup(func() {
			near.Close()
			far.Close()
		})
		newFakeBroker(far)
		reset := func(port int) error {
			return &net.OpError{Op: "read", Net: "tcp",
				Source: &net.TCPAddr{IP: net.IPv4(10, 42, 0, 7), Port: port},
				Addr:   &net.TCPAddr{IP: net.IPv4(10, 43, 0, 10), Port: 8883},
				Err:    errors.New("connection reset by peer")}
		}
		failures := []error{reset(51234), reset(51240), reset(51251),
			errors.New("remote error: tls: certificate required"), errors.New("remote error: tls: certificate required")}
		var attempts atomic.Int32
		connected := make(chan *Bus, 1)
		var log bytes.Buffer
		bus := newBus("pipe", "catalog/house/reporter", nil, func(b *Bus) { connected <- b }, nil)
		bus.log = &log
		bus.dial = func(context.Context) (net.Conn, error) {
			if attempt := int(attempts.Add(1)); attempt <= len(failures) {
				return nil, failures[attempt-1]
			}
			return near, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		ran := make(chan struct{})
		go func() {
			bus.Run(ctx)
			close(ran)
		}()
		waitForConnect(t, connected)
		cancel()
		<-ran

		want := `library.liken.sh: the MQTT client "catalog/house/reporter" cannot connect to the broker, and tries again: read tcp 10.43.0.10:8883: connection reset by peer
library.liken.sh: the MQTT client "catalog/house/reporter" cannot connect to the broker, and tries again: remote error: tls: certificate required
library.liken.sh: the MQTT client "catalog/house/reporter" connected to the broker again
`
		if got := log.String(); got != want {
			t.Errorf("the log is\n%s\nwant\n%s", got, want)
		}
	})
}

// When the broker's pod is replaced, the client's first dial can go out
// before kube-proxy drops the old pod's endpoint. The SYN then goes to
// an address where nothing answers, and the kernel retries it for about
// two minutes. The client gives up on such a dial, and its next dial, on
// a new source port, reaches the new pod.
func TestADialToAnEndpointThatNeverAnswersGivesWayToTheNextDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		oldNear, oldFar := net.Pipe()
		newNear, newFar := net.Pipe()
		t.Cleanup(func() {
			for _, conn := range []net.Conn{oldNear, oldFar, newNear, newFar} {
				conn.Close()
			}
		})
		oldBroker := newFakeBroker(oldFar)
		newFakeBroker(newFar)

		var dials atomic.Int32
		connected := make(chan *Bus, 2)
		bus := newBus("mqtt://bus.liken-system.svc", "library-operator", nil, func(b *Bus) { connected <- b }, nil)
		bus.log = io.Discard
		bus.dial = brokerDialer{address: "mqtt://bus.liken-system.svc", network: func(ctx context.Context, _ string) (net.Conn, error) {
			switch dials.Add(1) {
			case 1:
				return oldNear, nil
			case 2:
				<-ctx.Done()
				return nil, ctx.Err()
			default:
				return newNear, nil
			}
		}}.dial
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan struct{})
		t.Cleanup(func() {
			cancel()
			<-ended
		})
		go func() {
			defer close(ended)
			bus.Run(ctx)
		}()
		waitForConnect(t, connected)

		oldBroker.conn.Close()

		select {
		case <-connected:
		case <-time.After(10 * time.Second):
			t.Fatal("the client had not connected 10 s after the broker's pod went away, because it still waited on a dial to the old pod")
		}
	})
}
