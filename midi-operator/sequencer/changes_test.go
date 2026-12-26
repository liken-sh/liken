package sequencer

import (
	"errors"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/unix"
)

func subscribedEvent(kind uint8, c Connection) event {
	return event{kind: kind, data: [12]byte{c.From.Client, c.From.Port, c.To.Client, c.To.Port}}
}

func TestChanges(t *testing.T) {
	own := Address{ownClient, 0}
	cases := []struct {
		name string
		read read
		want int
	}{
		{"a port starts", read{events: []event{{kind: 63}}}, 1},
		{"several changes at once", read{events: []event{{kind: 60}, {kind: 63}, {kind: 65}}}, 1},
		{"others connect", read{events: []event{subscribedEvent(66, Connection{keyboard, synthesizer})}}, 1},
		{"others disconnect", read{events: []event{subscribedEvent(67, Connection{keyboard, synthesizer})}}, 1},
		{"events were lost", read{err: unix.ENOSPC}, 1},
		{"Silence connects", read{events: []event{subscribedEvent(66, Connection{own, synthesizer})}}, 0},
		{"Silence disconnects, and a port goes", read{events: []event{subscribedEvent(67, Connection{own, synthesizer}), {kind: 64}}}, 1},
		{"a note", read{events: []event{{kind: 6}}}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := studioRouter()
				s := r.join(t)
				r.reads <- c.read
				synctest.Wait()
				if got := len(s.Changes()); got != c.want {
					t.Errorf("got %d wakes, want %d", got, c.want)
				}
			})
		})
	}
}

func TestChangesDuringAListingBecomeOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		for range 5 {
			r.reads <- read{events: []event{{kind: 63}}}
		}
		synctest.Wait()
		if got := len(s.Changes()); got != 1 {
			t.Errorf("got %d wakes, want 1", got)
		}
	})
}

func TestChangesClosesWithTheRouter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := studioRouter().join(t)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if _, open := <-s.Changes(); open || s.Err() != nil {
			t.Errorf("open is %t and Err is %v after Close", open, s.Err())
		}
	})
}

func TestErrSaysWhyChangesClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := studioRouter()
		s := r.join(t)
		if s.Err() != nil {
			t.Errorf("Err is %v while the router works", s.Err())
		}
		r.reads <- read{err: unix.ENXIO}
		if _, open := <-s.Changes(); open || !errors.Is(s.Err(), unix.ENXIO) {
			t.Errorf("open is %t and Err is %v, want ENXIO", open, s.Err())
		}
	})
}
