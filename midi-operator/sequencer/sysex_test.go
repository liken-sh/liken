package sequencer

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/unix"
)

var identity = []byte{0xf0, 0x7e, 0x7f, 6, 1, 0xf7}

func TestSysExUsesAPrivatePortThatSilenceLeavesOpen(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	port := s.SysExPort()
	info := describe(*r.client(ownClient), *r.port(port))
	if port == s.own || port.Client != ownClient || info.IsSource() || info.IsDestination() || !info.Capabilities.Has(CapWrite|CapRead|CapNoExport) {
		t.Errorf("SysEx port %s has capabilities %#x", port, info.Capabilities)
	}
	if err := s.Connect(port, synthesizer); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(keyboard, port); err != nil {
		t.Fatal(err)
	}
	if err := s.Connect(keyboard, synthesizer); err != nil {
		t.Fatal(err)
	}
	if err := s.Silence(t.Context(), synthesizer); err != nil {
		t.Fatal(err)
	}
	if err := s.SendSysEx(synthesizer, identity); err != nil {
		t.Fatal(err)
	}
	want := []Connection{{keyboard, synthesizer}}
	if got, err := s.Connections(t.Context()); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

// snd_seq_write takes a 28-byte snd_seq_event with a packed snd_seq_ev_ext,
// then the bytes themselves, with no padding.
func TestSysExSendsOneDirectEventToTheChosenPort(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	if err := s.Connect(s.SysExPort(), synthesizer); err != nil {
		t.Fatal(err)
	}
	if err := s.SendSysEx(synthesizer, identity); err != nil {
		t.Fatal(err)
	}
	want := "820400fd000000000000000080011c00060000000000000000000000f07e7f0601f7"
	if len(r.writes) != 1 || hex.EncodeToString(r.writes[0]) != want {
		t.Errorf("wrote %x, want %s", r.writes, want)
	}
}

func TestSysExReportsAPortThatClosed(t *testing.T) {
	s := studioRouter().join(t)
	if err := s.SendSysEx(synthesizer, identity); !errors.Is(err, ErrPortGone) {
		t.Errorf("got %v, want ErrPortGone", err)
	}
}

func TestSendSysExRejectsAnIncompleteMessage(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"empty", nil}, {"no start", identity[1:]}, {"no end", identity[:5]}, {"status inside", []byte{0xf0, 0x90, 0xf7}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := studioRouter()
			s := r.join(t)
			if err := s.Connect(s.SysExPort(), synthesizer); err != nil {
				t.Fatal(err)
			}
			if err := s.SendSysEx(synthesizer, c.data); err == nil || len(r.sent) != 0 {
				t.Errorf("sent %x, got %v", c.data, err)
			}
		})
	}
}

// snd_seq_read pads the payload out to a whole number of 28-byte cells.
// The length in the header excludes that padding.
func received(from, to Address, data []byte) []byte {
	b := make([]byte, 28+((len(data)+27)/28)*28)
	b[0], b[1] = 130, 4
	b[12], b[13], b[14], b[15] = from.Client, from.Port, to.Client, to.Port
	binary.NativeEndian.PutUint32(b[16:], uint32(len(data)))
	copy(b[28:], data)
	return b
}

func expectMessages(t *testing.T, s *Sequencer, want ...Message) {
	t.Helper()
	synctest.Wait()
	var got []Message
	for len(s.Messages()) > 0 {
		got = append(got, <-s.Messages())
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRepliesFromSeveralPortsShareAReadWithAnnouncements(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		to := s.SysExPort()
		other := Address{28, 32}
		reply := append([]byte{0xf0}, make([]byte, 2048)...)
		reply = append(reply, 0xf7)
		r.reads <- read{raw: received(keyboard, to, reply[:1024])}
		r.reads <- read{raw: bytes.Join([][]byte{
			received(other, to, identity), (event{kind: 63}).append(nil),
			received(keyboard, to, reply[1024:]), received(other, s.own, identity),
		}, nil)}
		expectMessages(t, s, Message{other, identity}, Message{keyboard, reply})
		if len(s.Changes()) != 1 {
			t.Error("missed the port announcement")
		}
	})
}

func TestLostEventsInvalidatePartialSysEx(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		to := s.SysExPort()
		r.reads <- read{raw: received(keyboard, to, identity[:2])}
		r.reads <- read{err: unix.ENOSPC}
		r.reads <- read{raw: received(keyboard, to, identity[2:])}
		r.reads <- read{raw: received(keyboard, to, identity)}
		expectMessages(t, s, Message{}, Message{keyboard, identity})
	})
}

func TestSysExEndsWithItsSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		to := s.SysExPort()
		r.reads <- read{raw: received(keyboard, to, identity[:2])}
		r.reads <- read{events: []event{subscribedEvent(67, Connection{keyboard, to})}}
		r.reads <- read{raw: received(keyboard, to, identity[2:])}
		expectMessages(t, s)
		if len(s.Changes()) != 0 {
			t.Error("woke on our own subscription")
		}
	})
}

func TestSysExRecoversAfterAnOversizedMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		to := s.SysExPort()
		r.reads <- read{raw: received(keyboard, to, identity[:1])}
		for range 64 {
			r.reads <- read{raw: received(keyboard, to, make([]byte, 1024))}
		}
		r.reads <- read{raw: received(keyboard, to, identity)}
		expectMessages(t, s, Message{}, Message{keyboard, identity})
	})
}

func TestASlowReaderLearnsOfLostSysExAndNeverBlocksChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		for range cap(s.Messages()) + 10 {
			r.reads <- read{raw: received(keyboard, s.SysExPort(), identity)}
		}
		r.reads <- read{events: []event{{kind: 63}}}
		synctest.Wait()
		if len(s.Changes()) != 1 {
			t.Error("missed a port announcement")
		}
		var last Message
		for len(s.Messages()) > 0 {
			last = <-s.Messages()
		}
		if last.Data != nil {
			t.Error("no report of lost messages")
		}
		r.reads <- read{raw: received(keyboard, s.SysExPort(), identity)}
		expectMessages(t, s, Message{keyboard, identity})
	})
}

func TestMessagesCloseWithTheRouter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		r.reads <- read{err: unix.ENXIO}
		if _, open := <-s.Messages(); open || !errors.Is(s.Err(), unix.ENXIO) {
			t.Errorf("open is %v, Err is %v", open, s.Err())
		}
	})
}

func TestATruncatedSysExReadSignalsLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		r.reads <- read{raw: received(keyboard, s.SysExPort(), identity)[:28]}
		expectMessages(t, s, Message{})
		if len(s.Changes()) != 1 {
			t.Error("the caller didn't learn of missing announcements")
		}
	})
}

func TestASecondStartResynchronizesSysEx(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		r.reads <- read{raw: received(keyboard, s.SysExPort(), append([]byte{0xf0, 1}, identity...))}
		expectMessages(t, s, Message{}, Message{keyboard, identity})
	})
}

// The kernel can reuse an unplugged instrument's address before the
// node sees the announcement. Another connection can have the new
// port open already.
func TestSysExDoesNotSendToAReusedAddress(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	if err := s.Connect(keyboard, synthesizer); err != nil {
		t.Fatal(err)
	}
	if err := s.SendSysEx(synthesizer, identity); !errors.Is(err, ErrPortGone) || len(r.writes) != 0 {
		t.Errorf("wrote %x and got %v, want no write and ErrPortGone", r.writes, err)
	}
}

func TestSysExReportsAnUnplugDuringTheWrite(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	if err := s.Connect(s.SysExPort(), synthesizer); err != nil {
		t.Fatal(err)
	}
	r.deliver = func(event) error { return unix.ENODEV }
	if err := s.SendSysEx(synthesizer, identity); !errors.Is(err, ErrPortGone) {
		t.Errorf("got %v, want ErrPortGone", err)
	}
}

func TestSysExFragmentsEndWhenTheSourceGoes(t *testing.T) {
	for _, c := range []struct {
		name string
		kind uint8
	}{
		{"client", 61}, {"port", 64},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := studioRouter()
				s := r.join(t)
				to := s.SysExPort()
				r.reads <- read{raw: received(keyboard, to, identity[:2])}
				r.reads <- read{events: []event{{kind: c.kind, data: [12]byte{keyboard.Client, keyboard.Port}}}}
				r.reads <- read{raw: received(keyboard, to, identity[2:])}
				expectMessages(t, s)
				if len(s.Changes()) != 1 {
					t.Error("missed the removal of a port or client")
				}
			})
		})
	}
}
