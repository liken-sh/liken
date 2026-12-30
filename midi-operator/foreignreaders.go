package main

// Programs that read a clock or the notes of a Sequencer through the MIDI
// router itself, and not through a claim. Only a privileged program can, such
// as aseqdump on the machine. What our own pods read comes out of a cable, and
// the kernel drops what a cable's program doesn't read. A client of the router
// has a queue instead. When it's full, the kernel holds up whoever sends into
// it (snd_virmidi_output_trigger in sound/core/seq/seq_virmidi.c).
//
// The operator only says so. Somebody may listen on purpose, and the kernel
// announces no full queue.

import (
	"fmt"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// foreignReader is a program that reads a cable as a client of the router.
type foreignReader struct {
	cable   end
	at      sequencer.Address
	program string
}

// reading is one that was reported, with the port that it reads.
type reading struct {
	port    string
	at      sequencer.Address
	program string
}

// reportForeign reports each foreign reader once, until it goes. The caller
// holds mu.
func (n *node) reportForeign(now *routed, readers []foreignReader) {
	next := map[reading]bool{}
	tell := func(port, what, harm string, object events.ObjectReference) {
		cable, sent := now.wired.senders[port]
		for _, each := range readers {
			if !sent || each.cable != cable {
				continue
			}
			if object.UID == "" {
				// The operator can't read the object yet, and an Event without
				// its UID is one that nobody finds.
				continue
			}
			key := reading{port, each.at, each.program}
			next[key] = true
			if n.foreign[key] {
				continue
			}
			message := fmt.Sprintf("The program %q, client %d of the MIDI router on the machine %s, reads %s. "+
				"If it stops reading but stays connected, %s. End the program if you don't need it",
				each.program, each.at.Client, n.machine, what, harm)
			n.report(fmt.Sprintf("%s %s: %s", object.Kind, object.Name, message))
			object.APIVersion = apiVersion
			n.recorder.Warning(object, reasonForeignReader, message)
		}
	}
	for _, each := range now.programs.clocks {
		meta := each.Metadata
		tell(clockPort(n.machine, meta.Name, source), "this clock", "the clock and the notes stop for everybody",
			events.ObjectReference{Kind: clockKind, Name: meta.Name, UID: meta.UID})
	}
	for _, each := range now.programs.sequencers {
		meta := each.Metadata
		tell(each.port(n.machine), "the notes of this Sequencer", "these notes stop for everybody",
			events.ObjectReference{Kind: sequencerKind, Namespace: meta.Namespace, Name: meta.Name, UID: meta.UID})
	}
	n.foreign = next
}
