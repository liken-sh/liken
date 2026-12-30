package main

// What the notebook of the listener knows about the keyboards.

import (
	"testing"
	"time"
)

// Whether nobody plays an instrument is only known while each of its keyboards answers,
// and some time after it came.
func TestAKeyboardThatNobodyTouches(t *testing.T) {
	t.Parallel()
	on := []heardPortNotes{{Name: "keys", Connected: true}, {Name: "stage", Connected: true}}
	off := []heardPortNotes{{Name: "keys", Connected: true}, {Name: "stage"}}
	played := []heardPortNotes{{Name: "keys", Connected: true}, {Name: "stage", Connected: true, Channels: []heardChannel{{Channel: 1, Notes: []heardNote{{number: 60, start: 1}}}}}}
	cases := []struct {
		name  string
		lines [][]heardPortNotes
		ports []string
		want  bool
	}{
		{"before the first line", nil, []string{"keys"}, false},
		{"right after the first line", [][]heardPortNotes{on}, []string{"keys"}, false},
		{"after a while", [][]heardPortNotes{on, on}, []string{"keys", "stage"}, true},
		{"an instrument without a keyboard", [][]heardPortNotes{on, on}, nil, false},
		{"one of two is off", [][]heardPortNotes{on, off}, []string{"keys", "stage"}, false},
		{"one of two came back", [][]heardPortNotes{on, off, on}, []string{"keys", "stage"}, false},
		{"somebody plays", [][]heardPortNotes{on, played}, []string{"stage"}, false},
		{"somebody plays another instrument", [][]heardPortNotes{on, played}, []string{"keys"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := time.Now()
			book := newNotebook(now)
			for _, ports := range c.lines {
				now = now.Add(keyRings)
				book.hear(heardNotes{Ports: ports}, now)
			}
			if got := book.isUntouched(c.ports, now); got != c.want {
				t.Errorf("nobody plays: %v, want %v", got, c.want)
			}
			book.close(now)
			if book.isUntouched(c.ports, now.Add(keyRings)) {
				t.Error("without the listener somebody knows that nobody plays")
			}
		})
	}
}
