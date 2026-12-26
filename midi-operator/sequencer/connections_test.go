package sequencer

import (
	"errors"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestConnectionsLeavesOutTheAnnouncements(t *testing.T) {
	r := studioRouter()
	want := []Connection{{keyboard, synthesizer}, {keyboard, keyboard}}
	r.connections = slices.Clone(want)
	got, err := r.join(t).Connections(t.Context())
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestConnectAndDisconnectCanRepeat(t *testing.T) {
	s := studioRouter().join(t)
	steps := []struct {
		name string
		do   func(from, to Address) error
		want int
	}{
		{"connect", s.Connect, 1},
		{"connect again", s.Connect, 1},
		{"disconnect", s.Disconnect, 0},
		{"disconnect again", s.Disconnect, 0},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			if err := step.do(keyboard, synthesizer); err != nil {
				t.Fatal(err)
			}
			got, err := s.Connections(t.Context())
			if err != nil || len(got) != step.want {
				t.Errorf("got %v, %v, want %d connections", got, err, step.want)
			}
		})
	}
}

func TestDisconnectRemovesAnotherProgramsConnection(t *testing.T) {
	r := studioRouter()
	s := r.join(t)
	r.connections = append(r.connections, Connection{keyboard, synthesizer})
	if err := s.Disconnect(keyboard, synthesizer); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Connections(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v, want none", got, err)
	}
}

func TestConnectSaysWhyItFailed(t *testing.T) {
	gone := Address{99, 0}
	cases := []struct {
		name   string
		refuse error
		to     Address
		want   error
	}{
		{"raw MIDI open elsewhere", unix.EAGAIN, synthesizer, ErrBusy},
		{"exclusive connection", unix.EBUSY, synthesizer, ErrBusy},
		{"no such port", nil, gone, ErrPortGone},
		{"wrong direction", unix.EPERM, synthesizer, ErrNotPermitted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := studioRouter()
			r.refuse[synthesizer] = c.refuse
			if err := r.join(t).Connect(keyboard, c.to); !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
}

func TestDisconnectFromAPortThatIsGoneSucceeds(t *testing.T) {
	if err := studioRouter().join(t).Disconnect(keyboard, Address{99, 0}); err != nil {
		t.Error(err)
	}
}
