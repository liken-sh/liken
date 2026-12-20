package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTheBusRejectsIncompleteBrokerFrames(t *testing.T) {
	for _, frame := range []string{"\x20\x80", "\x20\x02\x01"} {
		t.Run(string(rune('0'+len(frame))), func(t *testing.T) {
			_, _, err := readPacket(bufio.NewReader(strings.NewReader(frame)))
			mustFail(t, err)
		})
	}
	mustFail(t, parseSuback([]byte{0, 1}))
}

func TestTheBusWaitsForAnAcceptedConnectionBeforeSubscribing(t *testing.T) {
	cases := []struct {
		name   string
		reply  []byte
		reason string
	}{
		{"wrong packet", []byte{mqttPingresp, 0}, "not a CONNACK"},
		{"missing code", []byte{mqttConnack, 1, 0}, "must be 2"},
		{"refused", []byte{mqttConnack, 2, 0, 5}, "refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, peer := net.Pipe()
				defer peer.Close()
				bus := newBus(pipeTarget, "player", nil, nil, nil)
				bus.dial = func(context.Context, *busTarget) (net.Conn, error) { return client, nil }
				bus.Subscribe("players/#")
				go func() {
					_, _, _ = readPacket(bufio.NewReader(peer))
					_, _ = peer.Write(tc.reply)
				}()
				connected, err := bus.runSession(t.Context(), pipeTarget, nil)
				mustMatch(t, connected, false)
				mustFail(t, err)
				mustMatch(t, strings.Contains(err.Error(), tc.reason), true)
				synctest.Wait()
			})
		})
	}
}

func TestTheBusRejectsOverlongFieldsAndAClosedBroker(t *testing.T) {
	for _, name := range []string{"player", strings.Repeat("x", mqttMaxFieldLength+1)} {
		t.Run(name[:4], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, peer := net.Pipe()
				peer.Close()
				bus := newBus(pipeTarget, name, nil, nil, nil)
				bus.dial = func(context.Context, *busTarget) (net.Conn, error) { return client, nil }
				connected, err := bus.runSession(t.Context(), pipeTarget, nil)
				mustMatch(t, connected, false)
				mustFail(t, err)
			})
		})
	}
}

func TestTheBusRefusesInvalidTrustBeforeDial(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ca.crt")
	mustSucceed(t, os.WriteFile(file, []byte("invalid"), 0600))
	target, err := parseBusAddressWith("mqtts://bus.example.org", nil, fileRoots(file))
	mustSucceed(t, err)
	bus := newBus(target, "player", nil, nil, nil)
	bus.network = func(context.Context, string) (net.Conn, error) { t.Fatal("dialed with invalid trust"); return nil, nil }
	_, err = bus.dialTarget(t.Context(), target)
	mustFail(t, err)
}

func TestTheBusSubscribesWhileConnectedAndDropsOverlongTopics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		long := strings.Repeat("f", mqttMaxFieldLength+1)
		bus.Subscribe(long)
		mustMatch(t, bus.Publish(long, nil, false), false)
		bus.Subscribe("players/#")
		mustMatch(t, waitForString(t, brokers[0].subs), "players/#")
		mustPublishNothing(t, brokers[0])
	})
}

func TestTheBusSkipsPacketZeroAndResendsDroppedFilters(t *testing.T) {
	bus := newBus(pipeTarget, "player", nil, nil, nil)
	bus.packetID = 65534
	bus.out = make(chan []byte, 1)
	bus.Subscribe("one")
	bus.Subscribe("two")
	first := <-bus.out
	mustMatch(t, first[2], byte(255))
	mustMatch(t, first[3], byte(255))
	bus.resubscribe(bus.out)
	mustMatch(t, len(bus.out), 1)
	out := make(chan []byte, 2)
	bus.resubscribe(out)
	mustMatch(t, len(out), 2)
	mustMatch(t, string((<-out)[6:9]), "one")
	mustMatch(t, string((<-out)[6:9]), "two")
}

func TestABrokerChangeInterruptsDialBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := newBus(pipeTarget, "player", nil, nil, nil)
		attempts := make(chan string, 2)
		bus.dial = func(ctx context.Context, target *busTarget) (net.Conn, error) {
			attempts <- target.address
			return nil, io.EOF
		}
		runBus(t, bus)
		synctest.Wait()
		mustMatch(t, waitForString(t, attempts), pipeTarget.address)
		changed := time.Now()
		bus.Retarget(&busTarget{address: "mqtt://next"})
		mustMatch(t, waitForString(t, attempts), "mqtt://next")
		mustMatch(t, time.Since(changed), time.Duration(0))
	})
}
