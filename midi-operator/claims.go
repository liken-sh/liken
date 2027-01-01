package main

// Claims on ports. A pod that claims a port gets a virtual cable of its
// own, and the router connects the cable to the port. So several pods can
// use one instrument, and none of them can reach any other port.
//
// The kubelet asks for a claim to be prepared before it starts the pod,
// and to be unprepared after the pod ended. A cable belongs to its claim
// for all of that time, also while the instrument is unplugged.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// hold is one device of a prepared claim: the port that the claim got,
// and the cable that stands for it in the pod. It's stored as JSON in the
// claim's CDI file. A pod plays on through an upgrade or a rollback, so
// each release has to read the files of the others: only add fields, and
// let each one be missing.
type hold struct {
	Request string `json:"request"`
	Pool    string `json:"pool"`
	Device  string `json:"device"`
	ShareID string `json:"shareID,omitempty"`
	Cable   cable  `json:"cable"`

	// Port is the MidiPort that the cable is connected to, as it was at the
	// preparation. For an entry of spec.hears, it's the one that the entry
	// found last.
	Port midiPort `json:"port"`

	// Allocated is the port that Device stands for, when it isn't Port.
	// Without it, they are the same.
	Allocated *midiPort `json:"allocated,omitempty"`

	// Claim is empty in a file of the release 2026.12.29-001 or an earlier
	// one. Such a claim is known only by its UID.
	Claim claimName `json:"claim,omitzero"`

	// Sequencer is the name of the Sequencer that has the claim, and
	// Channel the one that it plays on. They're here because the
	// Sequencer can be deleted before the claim ends, and then its notes
	// still have to end.
	Sequencer string `json:"sequencer,omitempty"`
	Channel   int    `json:"channel,omitempty"`

	// Prepared is when the claim got the cable. Two claims can have the
	// port of one MidiClock for a while, when somebody deleted the first pod
	// with --force. The newest one sends then.
	Prepared time.Time `json:"prepared,omitzero"`

	// Restarts is the status.restarts whose notes were ended already.
	Restarts int `json:"restarts,omitempty"`

	// ContainerRestarts is the same for the container of somebody's own pod.
	// It's nil until a pass has seen the container, and in a file of the release
	// 2026.12.30-006 or an earlier one. The restarts before that end no notes,
	// because the program may play again.
	ContainerRestarts *int `json:"containerRestarts,omitempty"`

	// UnpublishedMute says whether the notes of the Sequencer reach no
	// instrument, while the status of its MidiPort doesn't say the same. It's
	// written before the router changes, because the operator can restart
	// before it writes the status. It goes when the status is written. A file
	// that kept it would win over a mute that another release applies later.
	UnpublishedMute *bool `json:"unpublishedMute,omitempty"`
}

type claimName struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// device returns the port that the claim's device stands for. The
// ResourceSlice still describes the port from it when the instrument is
// unplugged.
func (h hold) device() midiPort {
	if h.Allocated != nil {
		return *h.Allocated
	}
	return h.Port
}

// sequencerOf returns the namespace and the name of the Sequencer that has the
// claim, if one does. Only the hold of the instrument has the name.
func sequencerOf(holds []hold) (claimName, bool) {
	at := slices.IndexFunc(holds, func(h hold) bool { return h.Sequencer != "" })
	if at < 0 {
		return claimName{}, false
	}
	return claimName{holds[at].Claim.Namespace, holds[at].Sequencer}, true
}

// sendsOn returns the port of the MidiClock or the Sequencer that the
// hold's cable sends on.
func (h hold) sendsOn(machine string) (midiPort, bool) {
	at := h.Port.Status
	switch {
	case at.Direction != destination:
		return midiPort{}, false
	case at.Clock != "":
		return midiPort{Metadata: metadata{Name: clockPort(machine, at.Clock, source)}, Status: midiPortStatus{Clock: at.Clock}}, true
	case h.Sequencer != "":
		return midiPort{
			Metadata: metadata{Name: sequencerPort(machine, h.Claim.Namespace, h.Sequencer)},
			Status:   midiPortStatus{Sequencer: h.Sequencer, SequencerNamespace: h.Claim.Namespace, Channel: h.Channel},
		}, true
	}
	return midiPort{}, false
}

// connection returns the one that the hold asks for. The program that
// sends a clock asks for none, because each follower asks for its own. An
// entry of spec.hears asks for none until it has a port.
func (h hold) connection(machine string) (connection, bool) {
	name := h.Port.Metadata.Name
	port, sends := h.sendsOn(machine)
	switch {
	case name == nothingHeard(machine).Metadata.Name:
		return connection{}, false
	case h.Port.Status.Direction == source:
		return connection{name, h.Cable.String()}, true
	case !sends:
		return connection{h.Cable.String(), name}, true
	case port.Status.Sequencer != "":
		return connection{port.Metadata.Name, name}, true
	}
	return connection{}, false
}

// prepare gives each device of a claim a cable and connects it. A claim
// gets all of its cables or none. One that has them already keeps them.
//
// One cable carries both directions, so a claim of one source and one
// destination has one cable for both. So do the clock and the notes of a
// Sequencer, however many other ports it hears.
//
// It makes the connections itself and doesn't leave them to the next
// pass, so that the pod's first notes arrive, and so that a port that
// refuses the connection is an Event on the pod.
func (n *node) prepare(ctx context.Context, claim *drav1.Claim, asked allocated) ([]hold, error) {
	devices := asked.devices
	n.mu.Lock()
	defer n.mu.Unlock()
	found, _, err := readInventory(ctx, n.router, n.machine, n.sysfs)
	if err != nil {
		return nil, err
	}
	// A card can have another number after the machine restarts. A file
	// from before that can name a cable that isn't there.
	held := n.holds[claim.Uid]
	var kept []cable
	for _, h := range held {
		if found.hasCable(h.Cable) {
			kept = append(kept, h.Cable)
		}
	}
	if len(kept) == len(devices) {
		return held, nil
	}

	programs := n.here.devices(n.machine)
	owner := asked.sequencer

	var holds []hold
	// lacking has the places in holds that need a cable.
	var lacking []int
	for index, device := range devices {
		// An allocation is immutable. Keep the cable of each device that
		// still has one, even if another card changed its number.
		if index < len(held) && found.hasCable(held[index].Cable) {
			holds = append(holds, held[index])
		} else {
			port, known := n.portOf(device.Device, found, programs, held)
			made := hold{Request: device.Request, Pool: device.Pool, Device: device.Device, ShareID: device.ShareID, Port: port, Prepared: time.Now()}
			switch entry := owner != nil && ofHears(device.Request); {
			case entry:
				made.Port = n.heardAtFirst(device.Request, owner, port, known, found, programs)
				if known && made.Port.Metadata.Name != port.Metadata.Name {
					made.Allocated = &port
				}
			case !known:
				return nil, fmt.Errorf("the MIDI port %s isn't plugged in, or its MidiClock or Sequencer is gone", device.Device)
			}
			if owner != nil && port.Status.Direction == destination {
				made.Sequencer, made.Channel, made.Restarts = owner.Metadata.Name, asked.channel, owner.Status.Restarts
			}
			holds = append(holds, made)
			lacking = append(lacking, index)
		}
		holds[index].Claim = claimName{claim.Namespace, claim.Name}
	}

	cards, forProgram := found.cards(), slices.ContainsFunc(holds, func(h hold) bool { return h.Port.Status.ofProgram() })
	if forProgram {
		cards = found.programCards()
	}
	free := found.freeCables(n.holds, cards)
	// taken is how many of the free cables the claim gets. shared is the one
	// of the pair, once it has one.
	taken, pair := 0, sharing(holds, owner != nil)
	var shared *cable
	for _, index := range pair {
		if !slices.Contains(lacking, index) {
			shared = &holds[index].Cable
		}
	}
	for _, index := range lacking {
		ofPair := slices.Contains(pair, index)
		if ofPair && shared != nil {
			holds[index].Cable = *shared
			continue
		}
		if taken < len(free) {
			holds[index].Cable = free[taken]
		}
		taken++
		if ofPair {
			shared = &holds[index].Cable
		}
	}
	if len(free) < taken {
		slices.SortFunc(kept, func(a, b cable) int { return cmp.Compare(a.String(), b.String()) })
		had := len(slices.Compact(kept))
		return nil, noCable(found, taken+had, len(free)+had, forProgram)
	}
	fresh := free[:taken]
	// Before making any connection, clear timestamp framing that a
	// program in an earlier claim may have left on an input.
	for _, c := range fresh {
		if err := n.reset(c); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("resetting %s: if the card was added after the pod started, replace the midi-operator-node pod on %s to claim it: %w", c.node(), n.machine, err)
			}
			return nil, fmt.Errorf("resetting %s: %w", c.node(), err)
		}
	}

	var made []link
	undo := func() {
		for _, l := range made {
			if err := n.router.Disconnect(found.address(l)); err != nil {
				n.report(fmt.Sprintf("disconnecting %s: %v", l, err))
			}
		}
	}
	next := maps.Clone(n.holds)
	next[claim.Uid] = holds
	muted := maps.Clone(n.mutes)
	if owner != nil {
		muted[sequencerPort(n.machine, claim.Namespace, claim.Name)] = owner.Spec.Muted
	}
	wired := wiringOf(n.machine, next, muted)
	for _, index := range lacking {
		c, asks := holds[index].connection(n.machine)
		if !asks {
			continue
		}
		l, needed := wired.linkOf(c)
		if !needed || !found.has(l) {
			continue
		}
		err := n.router.Connect(found.address(l))
		if err != nil && !errors.Is(err, sequencer.ErrPortGone) {
			undo()
			return nil, fmt.Errorf("connecting %s: %w", l, err)
		}
		if err == nil {
			made = append(made, l)
		}
	}
	if err := writeHolds(n.cdi, claim.Uid, holds); err != nil {
		undo()
		return nil, fmt.Errorf("writing the CDI file: %w", err)
	}
	n.holds, n.mutes = next, muted
	n.wake.signal()
	return holds, nil
}

// sharing returns the places of the source and the destination that have
// one cable, or none. In a claim of anybody else's, two sources and a
// destination have a cable each, as they had before a Sequencer could hear
// anything but its clock.
func sharing(holds []hold, ofSequencer bool) []int {
	from := slices.IndexFunc(holds, func(h hold) bool {
		return h.Port.Status.Direction == source && (len(holds) == 2 || ofSequencer && h.Request == clockRequest)
	})
	to := slices.IndexFunc(holds, func(h hold) bool { return h.Port.Status.Direction == destination })
	if from < 0 || to < 0 {
		return nil
	}
	return []int{from, to}
}

// portOf finds the port that a device of the ResourceSlice stands for. A
// claim that was prepared before can have a port that is unplugged now.
func (n *node) portOf(device string, found inventory, programs map[string]midiPort, held []hold) (midiPort, bool) {
	if port, there := portNamed(slug(n.machine)+"-"+device, found, programs); there {
		return port, true
	}
	index := slices.IndexFunc(held, func(h hold) bool { return h.Device == device })
	if index < 0 {
		return midiPort{}, false
	}
	return held[index].device(), true
}

// portNamed finds a port that the machine has now, by the name of its MidiPort.
func portNamed(name string, found inventory, programs map[string]midiPort) (midiPort, bool) {
	if at, plugged := found.jacks[name]; plugged {
		return midiPort{Metadata: metadata{Name: name}, Status: at.status}, true
	}
	port, declared := programs[name]
	return port, declared
}

// release ends a claim. The file goes last, so that a release that was
// interrupted starts again from the same record.
func (n *node) release(ctx context.Context, claim string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if holds := n.holds[claim]; len(holds) > 0 {
		found, _, err := readInventory(ctx, n.router, n.machine, n.sysfs)
		if err != nil {
			return err
		}
		current, _, err := found.links(ctx, n.router)
		if err != nil {
			return err
		}
		// The next claim can get the cables at once, so nothing may stay
		// connected to them, whoever asked for it.
		cables := map[end]bool{}
		for _, h := range holds {
			cables[h.Cable.end()] = true
		}
		wired := wiringOf(n.machine, n.holds, n.mutes)
		for _, l := range sorted(current) {
			if !l.touches(cables) {
				continue
			}
			if err := n.router.Disconnect(found.address(l)); err != nil {
				return fmt.Errorf("disconnecting %s: %w", l, err)
			}
			if !cables[l.to] {
				n.ring(l.to, wired.endingOf(l.from))
			}
		}
		// The next pass must not take these for sources that were lost,
		// and silence the instrument a second time.
		maps.DeleteFunc(n.fed, func(l link, _ ending) bool { return l.touches(cables) })
		// The next pass tries again what fails here, so an instrument that
		// doesn't take the messages doesn't keep the pod from ending.
		if err := n.silence(ctx, found); err != nil {
			n.report(err.Error())
		}
	}
	if err := removeHolds(n.cdi, claim); err != nil {
		return fmt.Errorf("deleting the CDI file: %w", err)
	}
	delete(n.holds, claim)
	n.wake.signal()
	return nil
}

// freeCables returns the cables of the given cards that no claim has, and
// the ones of the first card first.
func (i inventory) freeCables(holds map[string][]hold, cards []int) []cable {
	free := maps.Clone(i.cables)
	maps.DeleteFunc(free, func(c cable, _ sequencer.Address) bool { return !slices.Contains(cards, c.Card) })
	for _, held := range holds {
		for _, h := range held {
			delete(free, h.Cable)
		}
	}
	return slices.SortedFunc(maps.Keys(free), func(a, b cable) int {
		return cmp.Or(cmp.Compare(a.Card, b.Card), cmp.Compare(a.Device, b.Device))
	})
}

// cablesPerCard is how many cables snd_virmidi gives a card, unless its
// parameter midi_devs says fewer (sound/drivers/virmidi.c).
const cablesPerCard = 4

// noCable says why a claim got no cable and what to do. The kubelet shows
// it in an Event on the pod, and tries again.
func noCable(found inventory, wanted, free int, forProgram bool) error {
	if len(found.cables) == 0 {
		return errors.New("the machine has no virtual MIDI cables: add the module snd_virmidi to spec.modules of its Machine")
	}
	which := fmt.Sprintf("the machine's %d", len(found.cables))
	if forProgram {
		which = fmt.Sprintf("the %d that a MidiClock or a Sequencer can use, which are not on the first card,", len(found.freeCables(nil, found.programCards())))
	}
	// The parameter enable is an array with a value for each card, and by
	// default only the first is on.
	return fmt.Errorf("the claim needs %d virtual MIDI cables, and %d of %s are free: "+
		"delete a pod that claims a MIDI port, or set snd_virmidi.enable to \"%s\" in spec.moduleParameters of the Machine and restart it, to add %d cables",
		wanted, free, which, strings.Repeat("1,", len(found.cards()))+"1", cablesPerCard)
}
