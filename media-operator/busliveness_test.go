package main

import (
	"bufio"
	"context"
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
// the kernel retransmits for about 15 minutes (tcp_retries2), and the
// operator, a Remote's pod, and a Play's command sidecar have no bus.
// The same holds for a broker that accepts the connection and never
// sends the CONNACK.
func TestBusRedialsWhenTheBrokerStopsAnsweringPings(t *testing.T) {
	cases := []struct {
		name    string
		connack bool
	}{
		{"after the CONNACK", true},
		{"before the CONNACK", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				silentNear, silentFar := net.Pipe()
				liveNear, liveFar := net.Pipe()
				t.Cleanup(func() {
					for _, conn := range []net.Conn{silentNear, silentFar, liveNear, liveFar} {
						conn.Close()
					}
				})
				// The silent broker reads every packet and answers none,
				// as a peer that is gone does, except for the CONNACK
				// when the case sends one.
				go silentBroker(silentFar, c.connack)
				newFakeBroker(liveFar)

				conns := make(chan net.Conn, 2)
				conns <- silentNear
				conns <- liveNear
				connected := make(chan *Bus, 2)
				bus := newBus(pipeTarget, "media-operator", nil, func(b *Bus) { connected <- b }, nil)
				bus.log = io.Discard
				bus.dial = func(ctx context.Context, _ *busTarget) (net.Conn, error) {
					select {
					case conn := <-conns:
						return conn, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				runBus(t, bus)

				began := time.Now()
				if c.connack {
					waitForConnect(t, connected)
				}
				// Twice the keepalive is more than enough time for a
				// client that checks for a PINGRESP to give up and dial
				// again.
				select {
				case <-connected:
				case <-time.After(2 * busKeepalive * time.Second):
					t.Fatalf("the client kept the silent connection for %d s and never dialed again", 2*busKeepalive)
				}
				if waited := time.Since(began); waited < busSilenceLimit {
					t.Errorf("the client gave up on the broker after %v, want at least %v", waited, busSilenceLimit)
				}
			})
		})
	}
}

func silentBroker(conn net.Conn, connack bool) {
	reader := bufio.NewReader(conn)
	if _, _, err := readPacket(reader); err != nil {
		return
	}
	if connack {
		conn.Write([]byte{mqttConnack, 0x02, 0x00, 0x00})
	}
	io.Copy(io.Discard, conn)
}

// A QoS 0 PUBLISH gets no answer, so a client that publishes more often
// than the keepalive still sends PINGREQs to hear from the broker. A
// client that pinged only when it had written nothing would read nothing
// for busSilenceLimit and close a connection to a live broker.
func TestABusyPublisherKeepsItsConnectionToALiveBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 2, nil, nil)
		waitForConnect(t, connected)

		for range 120 {
			time.Sleep(5 * time.Second)
			bus.Publish("liken/media/remotes/den/tv/events", []byte("{}"), false)
			waitForPublish(t, brokers[0].pubs)
		}

		mustMatch(t, len(connected), 0)
	})
}

// In TLS 1.3 the client's handshake ends before the broker checks the
// client's certificate, so a broker that refuses the certificate sends
// its alert on the client's first read, where the client waits for the
// CONNACK. Mosquitto 2.1.4 with require_certificate does this. A pod
// whose certificate the broker refuses then redials forever, and the
// pod log is the only place a person can see why. The client logs the
// cause once, and not at each of the retries.
func TestTheClientLogsABrokerThatRefusesItsCertificate(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = log
	t.Cleanup(func() { os.Stderr = saved })

	synctest.Test(t, func(t *testing.T) {
		authority, other, files := newBusAuthority(t), newBusAuthority(t), newClientFiles(t)
		mustWrite(t, files.trust, authority.pem)
		files.writeClient(t, authority, "system:serviceaccount:den:media-client")
		// The broker accepts only clients of another CA.
		broker := newTLSBroker(t, authority, "bus.example", other)

		_, dialed, _ := startTLSBus(t, filesTarget(t, "mqtts://bus.example:8883", files), broker)
		receive(t, dialed, "dial")
		// A minute is at least five retries.
		time.Sleep(time.Minute)
		mustMatch(t, len(dialed) >= 4, true)
	})

	written, _ := os.ReadFile(log.Name())
	mustMatch(t, string(written),
		"bus: connecting to mqtts://bus.example:8883, and the client tries again until it connects: "+
			"waiting for the CONNACK: remote error: tls: unknown certificate authority\n")
}

// When the broker's pod is replaced, the client's first dial can go out
// before kube-proxy drops the old pod's endpoint. The SYN then goes to
// an address where nothing answers, and the kernel retries it for about
// two minutes. The client gives up on such a dial, and its next dial,
// on a new source port, reaches the new pod.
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
		bus := newBus(pipeTarget, "media-operator", nil, func(b *Bus) { connected <- b }, nil)
		bus.log = io.Discard
		bus.network = func(ctx context.Context, _ string) (net.Conn, error) {
			switch dials.Add(1) {
			case 1:
				return oldNear, nil
			case 2:
				<-ctx.Done()
				return nil, ctx.Err()
			default:
				return newNear, nil
			}
		}
		runBus(t, bus)
		waitForConnect(t, connected)

		oldBroker.conn.Close()

		select {
		case <-connected:
		case <-time.After(10 * time.Second):
			t.Fatal("the client had not connected 10 s after the broker's pod went away, because it still waited on a dial to the old pod")
		}
	})
}
