package sequencer

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

type control struct {
	channel    uint8
	controller uint32
	value      uint32
}

func controls(events []event) []control {
	var all []control
	for _, e := range events {
		all = append(all, control{e.data[0], binary.NativeEndian.Uint32(e.data[4:]), binary.NativeEndian.Uint32(e.data[8:])})
	}
	return all
}

func TestSilenceReleasesThePedalAndTheNotesOfEveryChannel(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	if err := s.Silence(t.Context(), synthesizer); err != nil {
		t.Fatal(err)
	}
	var want []control
	for channel := range uint8(16) {
		want = append(want, control{channel, 64, 0}, control{channel, 123, 0})
	}
	if got := controls(r.sent); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if slices.Contains(r.connections, Connection{s.own, synthesizer}) {
		t.Error("the port is still open")
	}
}

func TestSilenceFails(t *testing.T) {
	cases := []struct {
		name    string
		to      Address
		refuse  error
		deliver func(event) error
		want    error
	}{
		{"no such port", Address{99, 0}, nil, nil, ErrPortGone},
		{"raw MIDI open elsewhere", synthesizer, unix.EAGAIN, nil, ErrBusy},
		{"unplugged before the first message", synthesizer, nil, func(event) error { return unix.ENOENT }, ErrPortGone},
		{"unplugged halfway", synthesizer, nil, func(e event) error {
			return map[bool]error{true: unix.ENODEV}[e.data[0] == 8]
		}, ErrPortGone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := studioRouter()
			r.refuse[synthesizer] = c.refuse
			r.deliver = c.deliver
			s := r.join(t)
			if err := s.Silence(t.Context(), c.to); !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
			if slices.Contains(r.connections, Connection{s.own, c.to}) {
				t.Error("the port is still open")
			}
		})
	}
}

func TestSilenceGoesOnAfterAMessageThatFails(t *testing.T) {
	r := studioRouter()
	r.deliver = func(e event) error {
		return map[bool]error{true: unix.EMLINK}[e.data[0] == 0]
	}
	if err := r.join(t).Silence(t.Context(), synthesizer); !errors.Is(err, unix.EMLINK) {
		t.Errorf("got %v, want EMLINK", err)
	}
	if got := len(r.sent); got != 30 {
		t.Errorf("%d messages arrived, want the 30 of the other channels", got)
	}
}

func TestSilenceDoesNotStartAfterItsContextEnds(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Silence(ctx, synthesizer); !errors.Is(err, context.Canceled) || len(r.sent) != 0 {
		t.Errorf("got %v and %d messages, want context.Canceled and none", err, len(r.sent))
	}
}
