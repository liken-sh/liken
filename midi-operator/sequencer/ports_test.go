package sequencer

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

const (
	bothWays = CapRead | CapWrite | CapDuplex | CapSubsRead | CapSubsWrite
	hardware = TypeMIDIGeneric | TypeHardware | TypePort
)

var (
	keyboard    = Address{24, 0}
	synthesizer = Address{28, 0}
	software    = Address{130, 5}
)

// studioRouter has a keyboard, a synthesizer on the second device of its
// card, and a program.
func studioRouter() *fakeRouter {
	r := newRouter()
	r.addClient(clientInfo{client: 24, kind: clientTypeKernel, card: 2}, "Example Keys 25",
		fakePort{0, "Example Keys 25 MIDI 1", bothWays, hardware})
	r.addClient(clientInfo{client: 28, kind: clientTypeKernel, card: 3}, "Example Mixer",
		fakePort{0, "Example Mixer MIDI 1", CapWrite | CapSubsWrite, hardware},
		fakePort{32, "Example Mixer MIDI 2", CapRead | CapSubsRead, hardware})
	r.addClient(clientInfo{client: 130, kind: clientTypeUser, card: NoCard}, "player",
		fakePort{5, "out", CapRead | CapSubsRead | CapNoExport, TypeApplication})
	return r
}

func TestPortsListsEveryClientButItselfAndSystem(t *testing.T) {
	got, err := studioRouter().join(t).Ports(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Port{
		{keyboard, "Example Keys 25", "Example Keys 25 MIDI 1", KernelClient, 2, bothWays, hardware, &RawDevice{0, 0}},
		{synthesizer, "Example Mixer", "Example Mixer MIDI 1", KernelClient, 3, CapWrite | CapSubsWrite, hardware, &RawDevice{0, 0}},
		{Address{28, 32}, "Example Mixer", "Example Mixer MIDI 2", KernelClient, 3, CapRead | CapSubsRead, hardware, &RawDevice{1, 0}},
		{software, "player", "out", UserClient, NoCard, CapRead | CapSubsRead | CapNoExport, TypeApplication, nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestAMIDI2ClientHasNoRawDevice(t *testing.T) {
	r := newRouter()
	r.addClient(clientInfo{client: 24, kind: clientTypeKernel, card: 2, midiVersion: 2}, "Example Keys 2.0",
		fakePort{1, "Group 1", bothWays, hardware})
	ports, err := r.join(t).Ports(t.Context())
	if err != nil || len(ports) != 1 || ports[0].Raw != nil {
		t.Errorf("got %+v, %v, want one port with no raw device", ports, err)
	}
}

func TestPortDirections(t *testing.T) {
	cases := []struct {
		name                string
		capabilities        Capability
		source, destination bool
	}{
		{"both ways", bothWays, true, true},
		{"keyboard", CapRead | CapSubsRead, true, false},
		{"synthesizer", CapWrite | CapSubsWrite, false, true},
		{"no subscriptions", CapRead | CapWrite, false, false},
		{"no export", bothWays | CapNoExport, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			port := Port{Capabilities: c.capabilities}
			if port.IsSource() != c.source || port.IsDestination() != c.destination {
				t.Errorf("got source %t and destination %t", port.IsSource(), port.IsDestination())
			}
		})
	}
}

func TestListingStopsWithItsContext(t *testing.T) {
	s := studioRouter().join(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Ports(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}

func TestOpenTakesANameAndAPrivatePort(t *testing.T) {
	r := newRouter()
	s := r.join(t)
	if got := text(r.client(ownClient).name); got != "liken midi-operator" {
		t.Errorf("the client's name is %q", got)
	}
	own := describe(*r.client(ownClient), *r.port(s.own))
	if own.IsSource() || own.IsDestination() || !own.Capabilities.Has(CapWrite|CapNoExport) {
		t.Errorf("the port's capabilities are %#x", own.Capabilities)
	}
	if !slices.Contains(r.connections, Connection{Address{0, 1}, s.own}) {
		t.Error("the port isn't subscribed to the announcements")
	}
}

func TestOpenChecksTheProtocolVersion(t *testing.T) {
	cases := []struct {
		name    string
		version int32
		joins   bool
	}{
		{"the same", 1<<16 | 5, true},
		{"an older last number", 1<<16 | 1, true},
		{"another minor", 1<<16 | 1<<8, false},
		{"another major", 2 << 16, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := checkVersion(c.version); (err == nil) != c.joins {
				t.Errorf("got %v", err)
			}
		})
	}
	r := newRouter()
	r.version = 2 << 16
	if _, err := join(r); err == nil {
		t.Error("joined a router with another protocol")
	}
}

func TestOpenNamesAMissingDevice(t *testing.T) {
	if _, err := Open(t.TempDir() + "/seq"); err == nil {
		t.Error("opened a file that does not exist")
	}
}
