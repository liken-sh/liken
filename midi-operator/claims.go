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

	// Port is the MidiPort as it was at the preparation. The ResourceSlice
	// still describes the port from it when the instrument is unplugged.
	Port midiPort `json:"port"`

	// Claim is empty in a file of the release 2026.12.29-001 or an earlier
	// one. Such a claim is known only by its UID.
	Claim claimName `json:"claim,omitzero"`
}

type claimName struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// connection returns the one between the hold's cable and its port.
func (h hold) connection() connection {
	if h.Port.Status.Direction == source {
		return connection{h.Port.Metadata.Name, h.Cable.String()}
	}
	return connection{h.Cable.String(), h.Port.Metadata.Name}
}

// prepare gives each device of a claim a cable and connects it. A claim
// gets all of its cables or none. One that has them already keeps them.
//
// One cable carries both directions, so a claim of one source and one
// destination has one cable for both.
//
// It makes the connections itself and doesn't leave them to the next
// pass, so that the pod's first notes arrive, and so that a port that
// refuses the connection is an Event on the pod.
func (n *node) prepare(ctx context.Context, claim *drav1.Claim, devices []allocatedDevice) ([]hold, error) {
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

	var holds []hold
	// lacking has the places in holds that need a cable.
	var lacking []int
	directions := map[direction]int{}
	for index, device := range devices {
		// An allocation is immutable. Keep the cable of each device that
		// still has one, even if another card changed its number.
		if index < len(held) && found.hasCable(held[index].Cable) {
			holds = append(holds, held[index])
		} else {
			port, known := n.portOf(device.Device, found, held)
			if !known {
				return nil, fmt.Errorf("the MIDI port %s isn't plugged in", device.Device)
			}
			holds = append(holds, hold{Request: device.Request, Pool: device.Pool, Device: device.Device, ShareID: device.ShareID, Port: port})
			lacking = append(lacking, index)
		}
		holds[index].Claim = claimName{claim.Namespace, claim.Name}
		directions[holds[index].Port.Status.Direction]++
	}

	// cables has one for each place in lacking, and fresh the ones of them
	// that the claim didn't have.
	free := found.freeCables(n.holds, found.cards())
	needed := len(lacking)
	shared := len(devices) == 2 && directions[source] == 1
	if shared {
		needed = 1 - len(kept)
	}
	if len(free) < needed {
		return nil, noCable(found, needed+len(kept), len(free)+len(kept))
	}
	fresh := free[:needed]
	cables := fresh
	if shared {
		one := append(kept, fresh...)[0]
		cables = slices.Repeat([]cable{one}, len(lacking))
	}
	for at, index := range lacking {
		holds[index].Cable = cables[at]
	}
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
	for _, index := range lacking {
		for _, l := range linksOf(holds[index].connection()) {
			if !found.has(l) {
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
	}
	if err := writeHolds(n.cdi, claim.Uid, holds); err != nil {
		undo()
		return nil, fmt.Errorf("writing the CDI file: %w", err)
	}
	n.holds[claim.Uid] = holds
	n.wake.signal()
	return holds, nil
}

// portOf finds the port that a device of the ResourceSlice stands for. A
// claim that was prepared before can have a port that is unplugged now.
func (n *node) portOf(device string, found inventory, held []hold) (midiPort, bool) {
	name := slug(n.machine) + "-" + device
	if at, plugged := found.jacks[name]; plugged {
		return midiPort{Metadata: metadata{Name: name}, Status: at.status}, true
	}
	index := slices.IndexFunc(held, func(h hold) bool { return h.Device == device })
	if index < 0 {
		return midiPort{}, false
	}
	return held[index].Port, true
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
		current, err := found.links(ctx, n.router)
		if err != nil {
			return err
		}
		// The next claim can get the cables at once, so nothing may stay
		// connected to them, whoever asked for it.
		cables := map[end]bool{}
		for _, h := range holds {
			cables[h.Cable.end()] = true
		}
		for _, l := range sorted(current) {
			if !l.touches(cables) {
				continue
			}
			if err := n.router.Disconnect(found.address(l)); err != nil {
				return fmt.Errorf("disconnecting %s: %w", l, err)
			}
			if !cables[l.to] {
				n.ringing[l.to] = true
			}
		}
		// The next pass must not take these for sources that were lost,
		// and silence the instrument a second time.
		maps.DeleteFunc(n.fed, func(l link, _ bool) bool { return l.touches(cables) })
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
func noCable(found inventory, wanted, free int) error {
	if len(found.cables) == 0 {
		return errors.New("the machine has no virtual MIDI cables: add the module snd_virmidi to spec.modules of its Machine")
	}
	// The parameter enable is an array with a value for each card, and by
	// default only the first is on.
	return fmt.Errorf("the claim needs %d virtual MIDI cables, and %d of the machine's %d are free: "+
		"delete a pod that claims a MIDI port, or set snd_virmidi.enable to \"%s\" in spec.moduleParameters of the Machine and restart it, to add %d cables",
		wanted, free, len(found.cables), strings.Repeat("1,", len(found.cards()))+"1", cablesPerCard)
}
