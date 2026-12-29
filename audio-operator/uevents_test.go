package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// datagram builds a uevent datagram in the kernel's format, with a NUL
// byte after each part.
func datagram(header string, pairs ...string) []byte {
	return []byte(header + "\x00" + strings.Join(pairs, "\x00") + "\x00")
}

const (
	usbCardPath  = "/devices/pci0000:00/0000:00:14.0/usb1/1-6/1-6:1.0/sound/card1"
	inSoundClass = "SUBSYSTEM=sound"
)

func TestSoundEventFrom(t *testing.T) {
	cases := []struct {
		name     string
		datagram []byte
		want     bool
	}{
		{"a card that arrives", datagram("add@"+usbCardPath, "ACTION=add", inSoundClass), true},
		{"a card that leaves", datagram("remove@"+usbCardPath, "ACTION=remove", inSoundClass), true},
		{"a PCM device that arrives", datagram("add@"+usbCardPath+"/pcmC1D0p", inSoundClass), true},
		{"a change on a card that stays", datagram("change@"+usbCardPath, inSoundClass), false},
		{"another subsystem", datagram("add@/devices/virtual/input/input5", "SUBSYSTEM=input"), false},
		{"a libudev message", []byte("libudev\x00\xfe\xed\xca\xfe"), false},
		{"an empty datagram", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if event, ok := soundEventFrom(c.datagram); ok != c.want {
				t.Errorf("soundEventFrom(%q) = %+v, %v, want ok = %v", c.datagram, event, ok, c.want)
			}
		})
	}
}

// One plug of a card sends an event for each of its devices, and the log
// gets one line for it.
func TestOnlyTheCardAndALossGetALogLine(t *testing.T) {
	cases := []struct {
		name  string
		event soundEvent
		want  bool
	}{
		{"the card", soundEvent{Action: "remove", DevPath: usbCardPath}, true},
		{"its control device", soundEvent{Action: "remove", DevPath: usbCardPath + "/controlC1"}, false},
		{"its PCM device", soundEvent{Action: "remove", DevPath: usbCardPath + "/pcmC1D0p"}, false},
		{"lost datagrams", soundEvent{Action: lostEventsAction, DevPath: "no buffer space available"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.event.notable(); got != c.want {
				t.Errorf("notable() of %+v = %v, want %v", c.event, got, c.want)
			}
		})
	}
}

func TestLostUeventsProducesAnEventForErrorsThatDropDatagrams(t *testing.T) {
	cases := []struct {
		err  error
		lost bool
	}{
		{unix.ENOBUFS, true},
		{fmt.Errorf("receiving: %w", unix.ENOBUFS), true},
		{unix.EBADF, true},
		{unix.EAGAIN, false},
		{unix.EINTR, false},
	}
	for _, c := range cases {
		t.Run(c.err.Error(), func(t *testing.T) {
			event, lost := lostUevents(c.err)
			if lost != c.lost {
				t.Fatalf("lostUevents(%v) = %+v, %v, want lost = %v", c.err, event, lost, c.lost)
			}
			if lost && !strings.Contains(event.DevPath, c.err.Error()) {
				t.Errorf("the event is %+v, want it to include the error %q", event, c.err)
			}
		})
	}
}

// The reader takes any datagram socket, so a socket pair stands in for
// the kernel's side.
func TestTheUeventReaderDeliversSoundEventsUntilItsContextEnds(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("opening a socket pair: %v", err)
	}
	defer unix.Close(pair[0])
	var cancel [2]int
	if err := unix.Pipe2(cancel[:], unix.O_NONBLOCK); err != nil {
		t.Fatalf("opening the cancel pipe: %v", err)
	}
	for _, sent := range [][]byte{
		datagram("add@/devices/virtual/input/input5", "SUBSYSTEM=input"),
		datagram("remove@"+usbCardPath, inSoundClass),
	} {
		if err := unix.Sendto(pair[0], sent, 0, nil); err != nil {
			t.Fatalf("sending a datagram: %v", err)
		}
	}

	ctx, stop := context.WithTimeout(t.Context(), testTimeout)
	defer stop()
	events := make(chan soundEvent, 16)
	go readUevents(pair[1], cancel[0], events)
	select {
	case event := <-events:
		if want := (soundEvent{Action: "remove", DevPath: usbCardPath}); event != want {
			t.Errorf("the reader delivered %+v, want %+v", event, want)
		}
	case <-ctx.Done():
		t.Fatal("the reader delivered no event")
	}

	unix.Close(cancel[1])
	select {
	case event, open := <-events:
		if open {
			t.Errorf("the reader delivered %+v after its cancel, want a closed channel", event)
		}
	case <-time.After(testTimeout):
		t.Fatal("the reader did not end with its cancel")
	}
}

// A datagram to a UDP port that is closed makes the next receive fail
// once, and no kernel buffer has to overflow for it.
func TestTheUeventReaderReportsAFailedReceiveAsALoss(t *testing.T) {
	closed, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("opening a UDP port: %v", err)
	}
	port := closed.LocalAddr().(*net.UDPAddr).Port
	closed.Close()
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("opening a UDP socket: %v", err)
	}
	if err := unix.Connect(socket, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("connecting the UDP socket: %v", err)
	}
	if _, err := unix.Write(socket, []byte("refused")); err != nil {
		t.Fatalf("sending the datagram: %v", err)
	}
	var cancel [2]int
	if err := unix.Pipe2(cancel[:], unix.O_NONBLOCK); err != nil {
		t.Fatalf("opening the cancel pipe: %v", err)
	}
	defer unix.Close(cancel[1])

	events := make(chan soundEvent, 1)
	go readUevents(socket, cancel[0], events)
	select {
	case event := <-events:
		if event.Action != lostEventsAction {
			t.Errorf("the reader delivered %+v, want a report of lost events", event)
		}
	case <-time.After(testTimeout):
		t.Fatal("the reader delivered no report")
	}
}
