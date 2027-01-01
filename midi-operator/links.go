package main

// The two sets of connections. A connection is what a MidiConnection or a
// claim asks for, between two names. A link is what the kernel has,
// between two ends. Only wiring.linkOf turns one into the other. The
// router is changed by links alone, and the status of a MidiPort is made
// from the connections, because a person knows only the names.
//
// The port of a jack is one end, and has one name. The port of a MidiClock
// or a Sequencer is a name for the cable of the pod that sends on it, and
// has no end while no pod does.

import (
	"maps"
	"math/bits"
	"slices"
	"strings"
	"time"
)

// connection is one that somebody asked for, by the names of its two
// ports. A name is that of a MidiPort, or that of a claim's cable.
type connection struct{ from, to string }

// end is a jack or a cable: something that has an address in the router.
// A jack is known by the name of its MidiPort, and a cable by its own.
type end string

func (e end) isCable() bool { return strings.HasPrefix(string(e), cablePrefix) }

// link is a connection in the kernel.
type link struct{ from, to end }

func (l link) String() string { return string(l.from) + " to " + string(l.to) }

// touches reports whether one of the cables is an end of the link.
func (l link) touches(cables map[end]bool) bool { return cables[l.from] || cables[l.to] }

// wiring is what the claims say about the machine's cables.
type wiring struct {
	// senders has the cable that sends on each port of a MidiClock or a
	// Sequencer. Of two, it's the newest, and the other feeds nobody.
	senders map[string]end
	// readers has the cable on which each Sequencer hears its clock. It's the
	// one that it sends on, except in a claim that a release before
	// spec.hears prepared.
	readers map[string]end
	// listeners has the port of the Sequencer for each cable on which its
	// program hears something beside its clock.
	listeners map[end]string
	// endings has what a destination needs when it loses one of these
	// cables. For any other end, it's silence on every channel.
	endings map[end]ending
	// muted has the ports whose notes reach no instrument and no other
	// Sequencer.
	muted map[string]bool
}

// wiringOf reads the holds of every claim.
func wiringOf(machine string, holds map[string][]hold, muted map[string]bool) wiring {
	w := wiring{senders: map[string]end{}, readers: map[string]end{}, listeners: map[end]string{}, endings: map[end]ending{}, muted: muted}
	newest, read := map[string]time.Time{}, map[string]time.Time{}
	// The order by UID decides when the times are equal, or missing in the
	// file of an earlier release.
	for _, claim := range slices.Sorted(maps.Keys(holds)) {
		owner, owned := sequencerOf(holds[claim])
		for _, h := range holds[claim] {
			if owned && h.Port.Status.Direction == source {
				name := sequencerPort(machine, owner.Namespace, owner.Name)
				if ofHears(h.Request) {
					w.listeners[h.Cable.end()] = name
				} else if !h.Prepared.Before(read[name]) {
					w.readers[name], read[name] = h.Cable.end(), h.Prepared
				}
			}
			port, sends := h.sendsOn(machine)
			if !sends {
				continue
			}
			w.endings[h.Cable.end()] = endingOf(port.Status)
			if name := port.Metadata.Name; !h.Prepared.Before(newest[name]) {
				w.senders[name], newest[name] = h.Cable.end(), h.Prepared
			}
		}
	}
	return w
}

// linkOf returns the link that a connection needs. It returns false when
// the connection needs none, because the source is muted, or because one
// program would hear itself.
//
// An end of the link can be missing in the machine. The caller finds that
// out from the inventory, because a link whose source is gone still says
// which destination to silence.
func (w wiring) linkOf(c connection) (link, bool) {
	l := link{end(c.from), end(c.to)}
	if cable, sent := w.senders[c.from]; sent {
		l.from = cable
	}
	// A pod that claimed the port, such as a recorder, hears a muted Sequencer.
	// Another Sequencer doesn't, because it would play to notes that nobody
	// else hears.
	muted := w.muted[c.from] && (!l.to.isCable() || w.listeners[l.to] != "")
	return l, !muted && l.from != l.to
}

// connectionOf returns the connection that a link was made for.
func (w wiring) connectionOf(l link) connection {
	c := connection{string(l.from), string(l.to)}
	for port, cable := range w.senders {
		if cable == l.from {
			c.from = port
		}
	}
	return c
}

func (w wiring) endingOf(from end) ending {
	if known, sends := w.endings[from]; sends {
		return known
	}
	return ending{channels: everyChannel}
}

// ending is what a destination needs after it lost a source: the end of
// the notes on some channels, or Stop when the source was a clock.
type ending struct {
	// channels has a bit for each channel, the lowest for channel 1.
	channels uint16
	stop     bool
}

const everyChannel = 1<<16 - 1

// endingOf returns what the port of a MidiClock or a Sequencer leaves
// behind. A clock carries no notes. A Sequencer has notes only on its own
// channel, so a chord that somebody holds on another one sounds on.
func endingOf(port midiPortStatus) ending {
	switch {
	case port.Clock != "":
		return ending{stop: true}
	case port.Channel != 0:
		return ending{channels: 1 << (port.Channel - 1)}
	}
	return ending{channels: everyChannel}
}

func (e ending) and(other ending) ending {
	return ending{e.channels | other.channels, e.stop || other.stop}
}

// list returns the numbers of the channels, or none for all of them, as
// router.Silence takes them.
func (e ending) list() []int {
	var numbers []int
	for left := e.channels; left != 0 && e.channels != everyChannel; left &= left - 1 {
		numbers = append(numbers, bits.TrailingZeros16(left)+1)
	}
	return numbers
}
